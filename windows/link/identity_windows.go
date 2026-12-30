package link

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type identity struct {
	Private               []byte
	Phone, Name, IP, Room string
	Expires               int64
}
type Client struct {
	mu      sync.Mutex
	path    string
	id      identity
	key     *ecdsa.PrivateKey
	running bool
}

func randomID() string { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func public(k *ecdsa.PrivateKey) string {
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	return base64.StdEncoding.EncodeToString(der)
}
func dpapi(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 || len(data) > 65536 {
		return nil, errors.New("设备文件损坏")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
func New() (*Client, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return open(filepath.Join(root, "AudioLink", "device.bin"))
}
func open(path string) (*Client, error) {
	c := &Client{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		return c, c.Revoke()
	}
	if err != nil {
		return nil, err
	}
	raw, err := dpapi(b, false)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &c.id); err != nil {
		return nil, err
	}
	c.key, err = x509.ParseECPrivateKey(c.id.Private)
	return c, err
}

// Caller holds mu. Publish a new identity only after durable replacement.
func (c *Client) save(id identity) error {
	raw, err := json.Marshal(id)
	if err != nil {
		return err
	}
	b, err := dpapi(raw, true)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(c.path), "device-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	cerr := f.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	if err = os.Rename(f.Name(), c.path); err != nil {
		return err
	}
	c.id = id
	return nil
}

var busy = errors.New("请先停止发送")

func (c *Client) Revoke() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		return busy
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return err
	}
	if err = c.save(identity{Private: der}); err != nil {
		return err
	}
	c.key = k
	return nil
}
func (c *Client) Paired() string { c.mu.Lock(); defer c.mu.Unlock(); return c.id.Name }
func validate(addr, stun string) error {
	u, e := url.Parse(addr)
	if e != nil || u.Scheme != "wss" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return errors.New("请填写 wss://主机:端口/ws")
	}
	s, e := url.Parse("udp://" + strings.TrimPrefix(stun, "stun:"))
	if e != nil || !strings.HasPrefix(stun, "stun:") || s.Hostname() == "" || s.Port() == "" || s.User != nil || s.Path != "" || s.RawQuery != "" || s.Fragment != "" {
		return errors.New("请填写 stun:主机:端口")
	}
	return nil
}
func (c *Client) Pairing(addr, stun string) (string, error) {
	return c.pairing(addr, stun, false)
}

func (c *Client) ReplacePairing(addr, stun string) (string, error) {
	return c.pairing(addr, stun, true)
}

func (c *Client) pairing(addr, stun string, replace bool) (string, error) {
	if err := validate(addr, stun); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		return "", busy
	}
	if c.id.Phone != "" && !replace {
		return "", errors.New("请先解除已绑定手机")
	}
	id := c.id
	if replace {
		id = identity{Private: id.Private}
	}
	id.Room = randomID()
	id.Expires = time.Now().Add(5 * time.Minute).Unix()
	if err := c.save(id); err != nil {
		return "", err
	}
	b, err := json.Marshal(map[string]any{"url": addr, "stun": stun, "key": public(c.key), "room": id.Room, "expires": id.Expires})
	return string(b), err
}
