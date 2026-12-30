package link

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type envelope struct {
	Type string `json:"type"`
	Data string `json:"data"`
	Sig  string `json:"sig"`
}
type hello struct{ Key, Name, Nonce, IP string }
type description struct {
	SDP       string `json:"sdp"`
	Nonce     string `json:"nonce,omitempty"`
	Challenge string `json:"challenge"`
}

var b64 = base64.StdEncoding
var invalid = errors.New("对端身份或信令校验失败")

func (m envelope) digest(room string) []byte {
	h := sha256.Sum256([]byte(m.Type + "\n" + room + "\n" + m.Data))
	return h[:]
}
func sign(k *ecdsa.PrivateKey, room, kind string, v any) (envelope, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return envelope{}, err
	}
	m := envelope{Type: kind, Data: b64.EncodeToString(raw)}
	sig, err := ecdsa.SignASN1(rand.Reader, k, m.digest(room))
	m.Sig = b64.EncodeToString(sig)
	return m, err
}
func (m envelope) decode(v any) error {
	data, err := b64.DecodeString(m.Data)
	if err != nil || json.Unmarshal(data, v) != nil {
		return invalid
	}
	return nil
}
func (m envelope) valid(k *ecdsa.PublicKey, room, kind string) bool {
	sig, err := b64.DecodeString(m.Sig)
	return err == nil && m.Type == kind && ecdsa.VerifyASN1(k, m.digest(room), sig)
}
func authenticate(m envelope, id identity) (hello, *ecdsa.PublicKey, string, error) {
	var h hello
	fail := func() (hello, *ecdsa.PublicKey, string, error) { return hello{}, nil, "", invalid }
	if m.decode(&h) != nil || len(h.Name) > 160 || strings.TrimSpace(h.Name) == "" || strings.IndexFunc(h.Name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return fail()
	}
	if id.Phone != "" && h.Key != id.Phone {
		return fail()
	}
	if _, err := hex.DecodeString(h.Nonce); err != nil || len(h.Nonce) != 32 {
		return fail()
	}
	ip, err := netip.ParseAddr(h.IP)
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return fail()
	}
	der, err := b64.DecodeString(h.Key)
	if err != nil {
		return fail()
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	k, ok := pub.(*ecdsa.PublicKey)
	if err != nil || !ok || k.Curve != elliptic.P256() || !m.valid(k, id.Room, "hello") {
		return fail()
	}
	fp := sha256.Sum256(der)
	return h, k, fmt.Sprintf("%X", fp[:8]), nil
}

func read(ctx context.Context, w *websocket.Conn, kind string) (envelope, error) {
	var m envelope
	if wsjson.Read(ctx, w, &m) != nil {
		return m, errors.New("信令中断或超时")
	}
	if m.Type == "left" {
		return m, errors.New("手机已离线")
	}
	if m.Type == "error" {
		return m, errors.New("信令服务拒绝请求，请检查房间或重复登录")
	}
	if m.Type != kind {
		return m, invalid
	}
	return m, nil
}
func (c *Client) Run(ctx context.Context, cfg Config) error {
	if err := validate(cfg.URL, cfg.STUN); err != nil {
		return err
	}
	if cfg.Status == nil {
		cfg.Status = func(Status) {}
	}
	if cfg.Stream == nil || cfg.Confirm == nil || cfg.ConfirmIP == nil {
		return errors.New("未配置配对确认或音频采集")
	}
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return busy
	}
	c.running = true
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.running = false; c.mu.Unlock() }()
	delay := time.Second
	for ctx.Err() == nil {
		id := c.id
		if id.Phone == "" && time.Now().Unix() >= id.Expires {
			return errors.New("请生成新的配对码")
		}
		st := Status{Phone: id.Name, ConfirmedIP: id.IP, Signal: "连接中", State: "正在连接信令服务"}
		cfg.Status(st)
		start := time.Now()
		err := c.session(ctx, cfg, &st, id)
		if ctx.Err() != nil {
			break
		}
		if errors.Is(err, declined) {
			return err
		}
		if time.Since(start) > time.Minute {
			delay = time.Second
		}
		cfg.Status(Status{Phone: c.id.Name, ConfirmedIP: c.id.IP, Signal: "已断开", State: fmt.Sprintf("%v，%v 后重试", err, delay)})
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(15*time.Second, delay*2)
	}
	return nil
}

var declined = errors.New("未确认授权或直连规则，已停止")

type response struct {
	message envelope
	err     error
}

// Keep processing WebSocket pings while the user checks the fingerprint and rules.
func waitAnswer(ctx context.Context, w *websocket.Conn) <-chan response {
	result := make(chan response, 1)
	go func() {
		m, err := read(ctx, w, "answer")
		result <- response{m, err}
	}()
	return result
}

func (c *Client) session(ctx context.Context, cfg Config, st *Status, id identity) error {
	dial, cancel := context.WithTimeout(ctx, 12*time.Second)
	w, _, err := websocket.Dial(dial, cfg.URL, &websocket.DialOptions{HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}})
	cancel()
	if err != nil {
		return errors.New("WSS 连接失败，请检查地址、证书及网络")
	}
	defer w.CloseNow()
	stopClose := context.AfterFunc(ctx, func() { _ = w.CloseNow() })
	defer stopClose()
	w.SetReadLimit(65536)
	waiting, stop := context.WithCancel(ctx)
	defer stop()
	if id.Phone == "" {
		var expire context.CancelFunc
		waiting, expire = context.WithDeadline(waiting, time.Unix(id.Expires, 0))
		defer expire()
	}
	if err = wsjson.Write(waiting, w, map[string]string{"type": "join", "room": id.Room, "role": "pc"}); err != nil {
		return errors.New("信令注册失败")
	}
	if _, err = read(waiting, w, "joined"); err != nil {
		return err
	}
	st.Signal = "在线"
	st.State = "等待手机上线"
	cfg.Status(*st)
	if _, err = read(waiting, w, "ready"); err != nil {
		return err
	}
	m, err := read(waiting, w, "hello")
	if err != nil {
		return err
	}
	h, k, fp, err := authenticate(m, id)
	if err != nil {
		return err
	}
	answer := waitAnswer(ctx, w)
	st.IP = h.IP
	st.State = "核对设备和直连规则"
	cfg.Status(*st)
	if id.Phone == "" {
		if !cfg.Confirm(h.Name, fp) {
			return declined
		}
		if waiting.Err() != nil || time.Now().Unix() >= id.Expires {
			return invalid
		}
		id.Phone = h.Key
		id.Name = h.Name
		id.Expires = 0
		id.IP = ""
	}
	if id.IP != h.IP {
		if !cfg.ConfirmIP(h.IP, id.IP) {
			return declined
		}
		id.IP = h.IP
	}
	if waiting.Err() != nil {
		return invalid
	}
	if c.id.Phone != id.Phone || c.id.IP != id.IP {
		c.mu.Lock()
		err = c.save(id)
		c.mu.Unlock()
		if err != nil {
			return err
		}
	}
	st.Phone = id.Name
	st.ConfirmedIP = id.IP
	st.State = "正在收集 UDP 候选"
	cfg.Status(*st)
	return connect(ctx, w, cfg, st, id, c.key, k, h.Nonce, answer)
}
