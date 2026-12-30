package link

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/pion/webrtc/v4"
)

func TestIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device.bin")
	c, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Pairing("wss://example.org/ws", "stun:example.org:3478")
	if err != nil {
		t.Fatal(err)
	}
	next, err := open(path)
	if err != nil || public(next.key) != public(c.key) || next.id.Room != c.id.Room {
		t.Fatal("DPAPI persistence", err)
	}
	next.id.Expires = time.Now().Unix() - 1
	err = next.Run(t.Context(), Config{URL: "wss://example.org/ws", STUN: "stun:example.org:3478", Confirm: func(string, string) bool { return true }, ConfirmIP: func(string, string) bool { return true }, Stream: func(context.Context, func([]byte, time.Duration) error) error { return nil }})
	if err == nil || !strings.Contains(err.Error(), "配对码") {
		t.Fatal(err)
	}
	bound := next.id
	bound.Phone, bound.Name, bound.IP = "phone-key", "phone", "203.0.113.9"
	if err = next.save(bound); err != nil {
		t.Fatal(err)
	}
	if _, err = next.ReplacePairing("invalid", "stun:example.org:3478"); err == nil || next.Paired() != "phone" {
		t.Fatal("invalid settings must preserve pairing", err)
	}
	if _, err = next.ReplacePairing("wss://example.org/ws", "stun:example.org:3478"); err != nil {
		t.Fatal(err)
	}
	replaced, err := open(path)
	if err != nil || replaced.id.Room == bound.Room || replaced.id.Phone != "" || replaced.id.IP != "" || replaced.Paired() != "" {
		t.Fatal("replacement must persist a new room without the old phone", err)
	}
	if err = next.Revoke(); err != nil || public(next.key) == public(c.key) || next.id.Room != "" {
		t.Fatal("revocation", err)
	}
}
func TestAuthentication(t *testing.T) {
	phone, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := identity{Room: randomID(), Phone: public(phone)}
	h := hello{Key: id.Phone, Name: "mobile", Nonce: randomID(), IP: "203.0.113.7"}
	msg, _ := sign(phone, id.Room, "hello", h)
	if _, _, _, err := authenticate(msg, id); err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []identity{{Room: randomID()}, {Room: id.Room, Phone: "other"}} {
		if _, _, _, err := authenticate(msg, wrong); err == nil {
			t.Fatal("accepted replay or other phone")
		}
	}
	msg.Data += "A"
	if _, _, _, err := authenticate(msg, id); err == nil {
		t.Fatal("accepted edited data")
	}
	for _, addr := range []string{"::1", "192.168.1.10", "invalid"} {
		h.IP = addr
		msg, _ = sign(phone, id.Room, "hello", h)
		if _, _, _, err := authenticate(msg, id); err == nil {
			t.Fatal(addr)
		}
	}
	if validate("ws://example.org/ws", "stun:example.org:3478") == nil || validate("wss://example.org/ws", "turn:example.org:3478") == nil {
		t.Fatal("unsafe URL")
	}
}
func TestPath(t *testing.T) {
	p := &webrtc.ICECandidatePair{Local: &webrtc.ICECandidate{}, Remote: &webrtc.ICECandidate{Address: "203.0.113.1", Protocol: webrtc.ICEProtocolUDP}}
	if !allowed(p, p.Remote.Address) || allowed(p, "203.0.113.2") {
		t.Fatal("IP gate")
	}
	p.Remote.Typ = webrtc.ICECandidateTypeRelay
	if allowed(p, p.Remote.Address) {
		t.Fatal("relay")
	}
	if checkAnswer("a=rtpmap:111 opus/48000/2\r\na=fmtp:111 sprop-stereo=1", 96000) == nil {
		t.Fatal("mono")
	}
}

// Run the production offer and RTP pump over local interfaces. No capture,
// STUN service, external signaling or microphone is involved.
func TestWebRTC(t *testing.T) {
	addrs, _ := net.InterfaceAddrs()
	ip := ""
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() && n.IP.IsPrivate() {
			ip = n.IP.String()
			break
		}
	}
	if ip == "" {
		t.Skip("no private IPv4 interface")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	pcKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	phone, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	nonce := randomID()
	id := identity{Room: randomID(), IP: ip}
	received := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			received <- err
			return
		}
		defer conn.CloseNow()
		err = receive(ctx, conn, id, phone, &pcKey.PublicKey, nonce)
		received <- err
	}))
	defer server.Close()
	w, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.CloseNow()
	cfg := Config{Bitrate: 96000, Status: func(s Status) { t.Log(s.State, s.ICE) }, Stream: func(ctx context.Context, send func([]byte, time.Duration) error) error {
		for i := 0; ; i++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
			packet := []byte{0xf8, 0xff, 0xfe}
			if i == 1 {
				packet = nil
			}
			if err := send(packet, 20*time.Millisecond); err != nil {
				return err
			}
		}
	}}
	err = connect(ctx, w, cfg, &Status{}, id, pcKey, &phone.PublicKey, nonce, waitAnswer(ctx, w))
	if err == nil || ctx.Err() != nil {
		t.Fatal("expected disconnect after delivery", err)
	}
	select {
	case e := <-received:
		if e != nil {
			t.Fatal(e, err)
		}
	case <-time.After(time.Second):
		t.Fatal(err)
	}
}
func receive(ctx context.Context, w *websocket.Conn, id identity, phone *ecdsa.PrivateKey, pcKey *ecdsa.PublicKey, nonce string) error {
	msg, e := read(ctx, w, "offer")
	if e != nil {
		return e
	}
	var o description
	if !msg.valid(pcKey, id.Room, "offer") || msg.decode(&o) != nil || o.Nonce != nonce {
		return invalid
	}
	pc, e := webrtc.NewPeerConnection(webrtc.Configuration{})
	if e != nil {
		return e
	}
	defer pc.Close()
	packets := make(chan error, 1)
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		first, _, err := tr.ReadRTP()
		if err != nil {
			packets <- err
			return
		}
		second, _, err := tr.ReadRTP()
		if err != nil {
			packets <- err
			return
		}
		if second.Timestamp-first.Timestamp != 1920 || second.SequenceNumber-first.SequenceNumber != 1 || string(second.Payload) != "\xf8\xff\xfe" {
			packets <- errors.New("bad Opus RTP timing")
			return
		}
		packets <- nil
	})
	if e = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: o.SDP}); e != nil {
		return e
	}
	ans, e := pc.CreateAnswer(nil)
	if e != nil {
		return e
	}

	done := webrtc.GatheringCompletePromise(pc)
	if e = pc.SetLocalDescription(ans); e != nil {
		return e
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
	}
	m, e := sign(phone, id.Room, "answer", description{Challenge: o.Challenge, SDP: strings.Replace(pc.LocalDescription().SDP, "a=fmtp:111 ", "a=fmtp:111 stereo=1;", 1)})
	if e != nil {
		return e
	}
	if e = wsjson.Write(ctx, w, m); e != nil {
		return e
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case e = <-packets:
		return e
	}
}
