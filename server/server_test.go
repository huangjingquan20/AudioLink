package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/stun/v3"
)

func TestSTUN(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go serveSTUN(server)
	c, err := net.Dial("udp4", server.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	req := stun.MustBuild(stun.TransactionID, stun.BindingRequest, stun.Fingerprint)
	if _, err = c.Write(req.Raw); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1500)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	res := &stun.Message{Raw: buf[:n]}
	if err = res.Decode(); err != nil {
		t.Fatal(err)
	}
	if res.Type != stun.BindingSuccess || res.TransactionID != req.TransactionID || stun.Fingerprint.Check(res) != nil {
		t.Fatal("unexpected response")
	}
	var mapped stun.XORMappedAddress
	if err = mapped.GetFrom(res); err != nil || mapped.String() != c.LocalAddr().String() {
		t.Fatalf("wrong mapping: %v, %v", mapped, err)
	}
}

func TestBindingRejectsNonBinding(t *testing.T) {
	src := netip.MustParseAddrPort("192.0.2.1:34567")
	bad := stun.MustBuild(stun.TransactionID, stun.BindingRequest, stun.Fingerprint).Raw
	bad[len(bad)-1] ^= 1
	allocate := stun.MustBuild(stun.TransactionID, stun.NewType(stun.MethodAllocate, stun.ClassRequest)).Raw
	req := stun.MustBuild(stun.TransactionID, stun.BindingRequest).Raw
	for _, raw := range [][]byte{nil, []byte("RTP"), bad, allocate, append(req, 0, 0, 0, 0), req[:19]} {
		if binding(raw, src) != nil {
			t.Fatal("unexpected response to malformed or non-Binding packet")
		}
	}
}

type message = map[string]string

const roomA = "0123456789abcdef0123456789abcdef"

func dialer(t *testing.T) func(string, string) *websocket.Conn {
	t.Helper()
	s := httptest.NewTLSServer(routes())
	t.Cleanup(s.Close)
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	d := websocket.Dialer{TLSClientConfig: &tls.Config{RootCAs: roots}}
	return func(id, role string) *websocket.Conn {
		t.Helper()
		c, _, err := d.Dial("wss"+strings.TrimPrefix(s.URL, "https")+"/ws", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		send(t, c, message{"type": "join", "room": id, "role": role})
		return c
	}
}

func receive(t *testing.T, c *websocket.Conn, kind string) message {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	var m message
	if err := c.ReadJSON(&m); err != nil || m["type"] != kind {
		t.Fatalf("expected %s, got %v (%v)", kind, m, err)
	}
	return m
}

func send(t *testing.T, c *websocket.Conn, m message) {
	t.Helper()
	if err := c.WriteJSON(m); err != nil {
		t.Fatal(err)
	}
}

func signal(t *testing.T, kind string) message {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const sdp = "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 111\r\na=fingerprint:sha-256 test\r\n"
	p := message{"challenge": strings.Repeat("b", 32), "sdp": sdp}
	switch kind {
	case "hello":
		p = message{"ip": "192.0.2.1", "name": "test", "key": "test", "nonce": strings.Repeat("a", 32)}
	case "offer":
		p["nonce"] = strings.Repeat("a", 32)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return message{"type": kind, "data": base64.StdEncoding.EncodeToString(data), "sig": base64.StdEncoding.EncodeToString(sig)}
}

func TestWSSHandshake(t *testing.T) {
	dial := dialer(t)
	pc := dial(roomA, "pc")
	if receive(t, pc, "joined")["ip"] != "127.0.0.1" {
		t.Fatal("bad ip")
	}
	receive(t, dial(roomA, "pc"), "error")
	other := dial(strings.Repeat("a", 32), "phone")
	receive(t, other, "joined")
	phone := dial(roomA, "phone")
	receive(t, phone, "joined")
	receive(t, phone, "ready")
	receive(t, pc, "ready")
	for _, step := range []struct {
		src, dst *websocket.Conn
		kind     string
	}{{phone, pc, "hello"}, {pc, phone, "offer"}, {phone, pc, "answer"}} {
		m := signal(t, step.kind)
		send(t, step.src, m)
		if !reflect.DeepEqual(receive(t, step.dst, step.kind), m) {
			t.Fatal("envelope altered")
		}
	}
	send(t, phone, signal(t, "hello"))
	receive(t, phone, "error")
	receive(t, pc, "left")
	phone = dial(roomA, "phone")
	receive(t, phone, "joined")
	receive(t, phone, "ready")
	receive(t, pc, "ready")
	send(t, pc, signal(t, "hello"))
	receive(t, pc, "error")
	receive(t, phone, "left")
	send(t, other, signal(t, "hello"))
	receive(t, other, "error")
}

func TestWSSReject(t *testing.T) {
	dial := dialer(t)
	receive(t, dial("invalid", "pc"), "error")
	receive(t, dial(roomA, "guest"), "error")
	pc := dial(roomA, "pc")
	receive(t, pc, "joined")
	for _, kind := range []string{"audio", "bad data", "extra", "binary", "oversize", "answer"} {
		phone := dial(roomA, "phone")
		receive(t, phone, "joined")
		receive(t, phone, "ready")
		receive(t, pc, "ready")
		m := signal(t, "hello")
		switch kind {
		case "binary":
			phone.WriteMessage(websocket.BinaryMessage, []byte("test"))
		case "oversize":
			phone.WriteMessage(websocket.TextMessage, make([]byte, 65537))
		default:
			switch kind {
			case "bad data":
				m["data"] = "?"
			case "extra":
				m["extra"] = "forbidden"
			default:
				m["type"] = kind
			}
			send(t, phone, m)
		}
		receive(t, pc, "left")
	}
}

func TestInvalidExchange(t *testing.T) {
	for _, kind := range []string{"offer", "answer"} {
		dial := dialer(t)
		pc := dial(roomA, "pc")
		phone := dial(roomA, "phone")
		for _, c := range []*websocket.Conn{pc, phone} {
			receive(t, c, "joined")
			receive(t, c, "ready")
		}
		send(t, phone, signal(t, "hello"))
		receive(t, pc, "hello")
		src, dst := pc, phone
		if kind == "answer" {
			send(t, pc, signal(t, "offer"))
			receive(t, phone, "offer")
			src, dst = phone, pc
		}
		m := signal(t, kind)
		raw, _ := base64.StdEncoding.DecodeString(m["data"])
		m["data"] = base64.StdEncoding.EncodeToString([]byte(strings.NewReplacer(strings.Repeat("a", 32), roomA, strings.Repeat("b", 32), roomA).Replace(string(raw))))
		send(t, src, m)
		receive(t, src, "error")
		receive(t, dst, "left")
	}
}

func TestRejectAmbiguousJSON(t *testing.T) {
	for _, raw := range []string{`{"a":"a","a":"b"}`, `{"a":123}`, `{"a":{"b":"c"}}`, `{"a":"b"}{}`, `{"a":"b"`, `[]`} {
		if object([]byte(raw)) != nil {
			t.Fatal(raw)
		}
	}
}

func TestLimits(t *testing.T) {
	var l limiter
	a, b := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	if !l.allow(a, 1, 2, time.Minute) || l.allow(a, 1, 2, time.Minute) || !l.allow(b, 1, 2, time.Minute) || l.allow(b.Next(), 1, 2, time.Minute) {
		t.Fatal("limits not applied")
	}
	l.reset = time.Time{}
	if !l.allow(a, 1, 2, time.Minute) {
		t.Fatal("window did not reset")
	}
}
