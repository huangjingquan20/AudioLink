package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

var roomID = regexp.MustCompile("^[a-f0-9]{32}$")
var upgrade = websocket.Upgrader{HandshakeTimeout: 5 * time.Second}

type hub struct {
	mu    sync.Mutex
	rooms map[string]*room
	slots chan struct{}
	limit limiter
}

type room struct {
	pc, phone        *client
	next             string
	nonce, challenge string
}
type client struct {
	ws  *websocket.Conn
	out chan map[string]string
}

// Only the writer performs network writes. Queueing under the hub lock
// preserves joined/ready/left ordering without blocking other rooms.
func (c *client) send(msg map[string]string) {
	select {
	case c.out <- msg:
	default:
		c.ws.Close()
	}
}

func (c *client) writeLoop() {
	defer c.ws.Close()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case msg, ok := <-c.out:
			if !ok {
				return
			}
			c.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if c.ws.WriteJSON(msg) != nil {
				return
			}
		case <-ping.C:
			if c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
		}
	}
}

func (c *client) read() map[string]string {
	typ, b, err := c.ws.ReadMessage()
	if err != nil || typ != websocket.TextMessage || !utf8.Valid(b) {
		return nil
	}
	msg := object(b)
	if len(msg) != 3 {
		return nil
	}
	return msg
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || r.Header.Get("Origin") != "" || r.URL.RawQuery != "" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if !h.limit.allow(remote.Addr(), 20, 80, 10*time.Second) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	ws, err := upgrade.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &client{ws: ws, out: make(chan map[string]string, 8)}
	go c.writeLoop()
	defer close(c.out)
	ws.SetReadLimit(512)
	ws.SetReadDeadline(time.Now().Add(8 * time.Second))
	join := c.read()
	id, role := join["room"], join["role"]
	if join["type"] != "join" || !roomID.MatchString(id) || (role != "pc" && role != "phone") {
		c.send(map[string]string{"type": "error", "message": "invalid join"})
		return
	}
	if !h.join(id, role, remote.Addr().String(), c) {
		c.send(map[string]string{"type": "error", "message": "role occupied"})
		return
	}
	defer h.leave(id, c)
	ws.SetReadLimit(64 << 10)
	renew := func(string) error { return ws.SetReadDeadline(time.Now().Add(60 * time.Second)) }
	renew("")
	ws.SetPongHandler(renew)
	for {
		msg := c.read()
		if !h.forward(id, c, msg) {
			c.send(map[string]string{"type": "error", "message": "invalid signal"})
			return
		}
	}
}

func (h *hub) join(id, role, ip string, c *client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.rooms[id]
	if r == nil {
		r = &room{}
		h.rooms[id] = r
	}
	slot := &r.pc
	if role == "phone" {
		slot = &r.phone
	}
	if *slot != nil {
		return false
	}
	*slot = c
	c.send(map[string]string{"type": "joined", "ip": ip})
	if r.pc != nil && r.phone != nil {
		r.next = "hello"
		r.pc.send(map[string]string{"type": "ready"})
		r.phone.send(map[string]string{"type": "ready"})
	}
	return true
}

func (h *hub) leave(id string, c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.rooms[id]
	r.next = ""
	r.nonce, r.challenge = "", ""
	if r.pc == c {
		r.pc = nil
	} else {
		r.phone = nil
	}
	switch {
	case r.pc != nil:
		r.pc.send(map[string]string{"type": "left"})
	case r.phone != nil:
		r.phone.send(map[string]string{"type": "left"})
	default:
		delete(h.rooms, id)
	}
}

// Only one signed handshake per pair. A room ID is a rendezvous key,
// never a substitute for device authentication by the clients.
func (h *hub) forward(id string, c *client, msg map[string]string) bool {
	// Validate outside the lock, then bind replies to this active exchange.
	p := payload(msg)
	if p == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.rooms[id]
	if r.next == "" || msg["type"] != r.next {
		return false
	}
	if r.next == "offer" {
		if c != r.pc || p["nonce"] != r.nonce {
			return false
		}
		r.challenge = p["challenge"]
		r.phone.send(msg)
		r.next = "answer"
	} else {
		if c != r.phone || (r.next == "answer" && p["challenge"] != r.challenge) {
			return false
		}
		r.pc.send(msg)
		if r.next == "hello" {
			r.nonce = p["nonce"]
			r.next = "offer"
		} else {
			r.next = ""
		}
	}
	return true
}

// Only flat, unambiguous string objects are accepted at both levels.
func object(raw []byte) map[string]string {
	if !utf8.Valid(raw) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	fields := make(map[string]string)
	for d.More() {
		key, err := d.Token()
		k, ok := key.(string)
		if err != nil || !ok || len(fields) >= 4 || fields[k] != "" {
			return nil
		}
		value, err := d.Token()
		s, ok := value.(string)
		if err != nil || !ok || s == "" {
			return nil
		}
		fields[k] = s
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return nil
	}
	if _, err := d.Token(); err != io.EOF {
		return nil
	}
	return fields
}

func payload(msg map[string]string) map[string]string {
	if len(msg["sig"]) > 96 || (msg["type"] == "hello" && len(msg["data"]) > 4096) {
		return nil
	}
	sig, err := base64.StdEncoding.Strict().DecodeString(msg["sig"])
	if err != nil || len(sig) < 8 || len(sig) > 72 || sig[0] != 0x30 || int(sig[1]) != len(sig)-2 {
		return nil
	}
	data, err := base64.StdEncoding.Strict().DecodeString(msg["data"])
	if err != nil {
		return nil
	}
	p := object(data)
	switch msg["type"] {
	case "hello":
		ip, err := netip.ParseAddr(p["ip"])
		if err != nil || !ip.Is4() || !roomID.MatchString(p["nonce"]) || p["name"] == "" || len(p["name"]) > 160 || p["key"] == "" || len(p["key"]) > 256 {
			return nil
		}
	case "offer", "answer":
		if msg["type"] == "offer" {
			if len(p) != 3 || !roomID.MatchString(p["nonce"]) {
				return nil
			}
		} else if len(p) != 2 {
			return nil
		}
		sdp := p["sdp"]
		if !roomID.MatchString(p["challenge"]) || !strings.HasPrefix(sdp, "v=0") || !strings.Contains(sdp, "\nm=audio ") || !strings.Contains(sdp, "\na=fingerprint:") {
			return nil
		}
	default:
		return nil
	}
	return p
}
