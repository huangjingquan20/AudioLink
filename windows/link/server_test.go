package link

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Build the actual server and exercise its wire format with signed SDP and
// local UDP media. The test CA is scoped to two test connections.
func TestServer(t *testing.T) {
	if testing.Short() {
		t.Skip("server build")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "test-server.exe")
	build := exec.Command("go", "build", "-o", exe, ".")
	build.Dir = "../../server"
	if log, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, log)
	}
	s := httptest.NewTLSServer(http.NotFoundHandler())
	cert := s.Certificate()
	pair := s.TLS.Certificates[0]
	s.Close()
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, typ string, data []byte) string {
		path := filepath.Join(dir, name)
		if e := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: data}), 0600); e != nil {
			t.Fatal(e)
		}
		return path
	}
	listen, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listen.Addr().String()
	listen.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-cert", write("cert", "CERTIFICATE", cert.Raw), "-key", write("key", "PRIVATE KEY", key), "-wss", addr, "-stun", "127.0.0.1:0")
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	for i := 0; i < 100; i++ {
		c, e := net.DialTimeout("tcp4", addr, time.Millisecond*50)
		if e == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	url := "wss://" + addr + "/ws"
	if c, _, e := websocket.Dial(ctx, url, nil); e == nil {
		c.CloseNow()
		t.Fatal("accepted untrusted certificate")
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	opts := &websocket.DialOptions{HTTPClient: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}}
	id := identity{Room: randomID()}
	join := func(role string) *websocket.Conn {
		c, _, err := websocket.Dial(ctx, url, opts)
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadLimit(65536)
		if err = wsjson.Write(ctx, c, map[string]string{"room": id.Room, "type": "join", "role": role}); err != nil {
			t.Fatal(err)
		}
		if _, err = read(ctx, c, "joined"); err != nil {
			t.Fatal(err)
		}
		return c
	}
	w := join("pc")
	defer w.CloseNow()
	other := join("phone")
	defer other.CloseNow()
	for _, c := range []*websocket.Conn{w, other} {
		if _, err = read(ctx, c, "ready"); err != nil {
			t.Fatal(err)
		}
	}
	pcKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	phone, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	nonce := randomID()
	hello, _ := sign(phone, id.Room, "hello", map[string]string{"name": "测试手机", "ip": "203.0.113.7", "key": public(phone), "nonce": nonce})
	if err = wsjson.Write(ctx, other, hello); err != nil {
		t.Fatal(err)
	}
	msg, err := read(ctx, w, "hello")
	if err != nil {
		t.Fatal(err)
	}
	h, pub, _, err := authenticate(msg, id)
	if err != nil {
		t.Fatal(err)
	}
	// In a lab replace the authenticated documentation address with the test NIC.
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() && n.IP.IsPrivate() {
			id.IP = n.IP.String()
			break
		}
	}
	if id.IP == "" {
		t.Skip("no private IPv4 interface")
	}
	result := make(chan error, 1)
	go func() { result <- receive(ctx, other, id, phone, &pcKey.PublicKey, nonce); other.CloseNow() }()
	cfg := Config{Bitrate: 96000, Status: func(s Status) { t.Log(s.State, s.ICE) }, Stream: func(ctx context.Context, send func([]byte, time.Duration) error) error {
		for _, packet := range [][]byte{{0xf8, 0xff, 0xfe}, nil, {0xf8, 0xff, 0xfe}} {
			if e := send(packet, time.Millisecond*20); e != nil {
				return e
			}
			time.Sleep(20 * time.Millisecond)
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	err = connect(ctx, w, cfg, &Status{}, id, pcKey, pub, h.Nonce, waitAnswer(ctx, w))
	if err == nil || ctx.Err() != nil {
		t.Fatal(err)
	}
	select {
	case e := <-result:
		if e != nil {
			t.Fatal(e, err)
		}
	case <-time.After(time.Second):
		t.Fatal(err)
	}
}
