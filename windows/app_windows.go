package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"audiolink/windows/audio"
	"audiolink/windows/link"
	"github.com/skip2/go-qrcode"
	"golang.org/x/sys/windows/registry"
)

type settings struct {
	URL, STUN, Device       string
	Bitrate                 int
	FEC, DTX, Auto, Startup bool
	ShortFrames             bool
}
type totals struct {
	Date, Month    string
	Today, Monthly uint64
}

func (t *totals) add(now time.Time, n uint64) {
	d, m := now.Format("2006-01-02"), now.Format("2006-01")
	if t.Date != d {
		t.Date = d
		t.Today = 0
	}
	if t.Month != m {
		t.Month = m
		t.Monthly = 0
	}
	t.Today += n
	t.Monthly += n
}

type view struct {
	link.Status
	totals
	Running, Paused, Stopping      bool
	Paired, QR, Code, Audio, Error string
	Prompt, Question, Value        string
	Upload, Download, Encoded      float64
	Seconds                        int
	History                        []string
}
type app struct {
	sync.Mutex
	client                  *link.Client
	path, dll               string
	cfg                     settings
	v                       view
	cancel, stopCapture     context.CancelFunc
	sessionDone             chan struct{}
	nextPair                *settings
	answer                  chan bool
	expires, last, measured time.Time
	encoded                 atomic.Uint64
	target                  atomic.Int32
	show                    func()
}

func openApp(path string) (*app, error) {
	c, err := link.New()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	a := &app{client: c, path: path, dll: filepath.Join(filepath.Dir(exe), "libopus.dll"), cfg: settings{Bitrate: 48000, DTX: true}}
	a.v.Paired = c.Paired()
	for file, p := range map[string]any{"settings.json": &a.cfg, "traffic.json": &a.v.totals} {
		b, err := os.ReadFile(filepath.Join(path, file))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, p); err != nil {
			return nil, fmt.Errorf("无法读取 %s，请检查或移走该文件", file)
		}
	}
	return a, nil
}

func save(path string, data any) error {
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "new-*")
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
	return os.Rename(f.Name(), path)
}

func startup(enabled bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enabled {
		err = k.DeleteValue("AudioLink")
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue("AudioLink", `"`+path+`" --tray`)
}

func (a *app) configure(c settings) error {
	if a.v.Running {
		return errors.New("请先停止会话")
	}
	c.URL = strings.TrimSpace(c.URL)
	c.STUN = strings.TrimSpace(c.STUN)
	if strings.ContainsAny(c.URL+c.STUN, "@?#") {
		return errors.New("服务地址不可包含账号、参数或片段")
	}
	switch c.Bitrate {
	case 32000, 48000, 64000, 96000, 128000, 192000:
	default:
		return errors.New("音质无效")
	}
	if c.Startup != a.cfg.Startup {
		if err := startup(c.Startup); err != nil {
			return err
		}
	}
	if err := save(filepath.Join(a.path, "settings.json"), c); err != nil {
		if c.Startup != a.cfg.Startup {
			_ = startup(a.cfg.Startup)
		}
		return err
	}
	a.cfg = c
	return nil
}

func (a *app) history(s string) {
	if s == "" {
		return
	}
	a.v.History = append([]string{time.Now().Format("15:04:05") + "   " + s}, a.v.History...)
	if len(a.v.History) > 24 {
		a.v.History = a.v.History[:24]
	}
}

func (a *app) status(s link.Status) {
	a.Lock()
	defer a.Unlock()
	now := time.Now()
	if s.State != a.v.State {
		a.history(s.State)
	}
	prev := a.v.Status
	if s.Since != prev.Since {
		a.last = time.Time{}
		prev = link.Status{}
		a.v.Upload = 0
		a.v.Download = 0
	}
	if !s.Since.IsZero() && s.Sent >= prev.Sent && s.Received >= prev.Received {
		tx, rx := s.Sent-prev.Sent, s.Received-prev.Received
		if !a.last.IsZero() {
			sec := now.Sub(a.last).Seconds()
			if sec > 0 {
				a.v.Upload = float64(tx) / sec
				a.v.Download = float64(rx) / sec
			}
		}
		a.v.totals.add(now, tx+rx)
		a.last = now
	}
	if s.Phone != "" && s.ConfirmedIP != "" {
		a.clearCode()
		a.v.Paired = s.Phone
	}
	if s.Since.IsZero() {
		a.v.Audio = ""
	}
	a.v.Status = s
}

func (a *app) ask(ctx context.Context, q, value string) bool {
	a.Lock()
	ch := make(chan bool, 1)
	a.answer = ch
	a.v.Question = q
	a.v.Value = value
	a.v.Prompt = rand.Text()
	a.Unlock()
	a.show()
	defer func() {
		a.Lock()
		a.answer = nil
		a.v.Question = ""
		a.v.Value = ""
		a.v.Prompt = ""
		a.Unlock()
	}()
	select {
	case yes := <-ch:
		return yes && ctx.Err() == nil
	case <-ctx.Done():
		return false
	case <-time.After(2 * time.Minute):
		return false
	}
}

func (a *app) stream(ctx context.Context, send func([]byte, time.Duration) error) error {
	a.Lock()
	cfg := a.cfg
	a.Unlock()
	a.target.Store(int32(cfg.Bitrate))
	defer func() { a.Lock(); a.v.Audio = ""; a.stopCapture = nil; a.Unlock() }()
	for ctx.Err() == nil {
		a.Lock()
		if a.v.Paused {
			a.v.Audio = "已暂停采集"
			a.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
			continue
		}
		capture, cancel := context.WithCancel(ctx)
		a.stopCapture = cancel
		a.Unlock()
		c := audio.Config{DLL: a.dll, Device: cfg.Device, Bitrate: cfg.Bitrate, FEC: cfg.FEC, DTX: cfg.DTX, ShortFrames: cfg.ShortFrames,
			Report: func(s string) {
				a.Lock()
				defer a.Unlock()
				if a.v.Audio != s {
					a.history(s)
				}
				a.v.Audio = s
			},
			Meter: func(n int) { a.encoded.Add(uint64(n)) },
			Target: func() int {
				a.Lock()
				loss := a.v.Loss
				if !a.v.HasRTCP {
					loss = -1
				}
				a.Unlock()
				b := int(a.target.Load())
				switch {
				case loss >= 5:
					b = max(32000, b*4/5)
				case loss >= 0 && loss < 2:
					b = min(cfg.Bitrate, b+4000)
				}
				a.target.Store(int32(b))
				return b
			},
		}
		err := c.Run(capture, send)
		interrupted := capture.Err() != nil
		cancel()
		if !interrupted {
			return err
		}
	}
	return ctx.Err()
}

func (a *app) clearCode() { a.v.QR = ""; a.v.Code = "" }
func (a *app) start(pair bool) error {
	return a.startSession(pair, false)
}

func (a *app) replacePair(c settings) error {
	if err := a.configure(c); err != nil {
		return err
	}
	return a.startSession(true, true)
}

func (a *app) startSession(pair, replace bool) error {
	if a.v.Running {
		return errors.New("请先停止当前会话")
	}
	s := a.cfg
	if pair {
		makeCode := a.client.Pairing
		if replace {
			makeCode = a.client.ReplacePairing
		}
		code, err := makeCode(s.URL, s.STUN)
		if err != nil {
			return err
		}
		png, err := qrcode.Encode(code, qrcode.Medium, -4)
		if err != nil {
			return err
		}
		a.v.Code = code
		if replace {
			a.v.Paired = ""
		}
		a.v.QR = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		a.expires = time.Now().Add(5 * time.Minute)
	} else if a.v.Paired == "" {
		return errors.New("请先生成配对码")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.v.Running = true
	a.v.Paused = false
	a.v.Error = ""
	done := make(chan struct{})
	a.sessionDone = done
	go func() {
		defer close(done)
		defer cancel()
		err := a.client.Run(ctx, link.Config{
			URL: s.URL, STUN: s.STUN, Bitrate: s.Bitrate, FEC: s.FEC, Status: a.status, Stream: a.stream,
			Confirm: func(name, fp string) bool {
				return a.ask(ctx, "仅在手机名称和公钥指纹均匹配时授权\n"+name, fp)
			},
			ConfirmIP: func(ip, old string) bool {
				if old == "" {
					old = "未配置"
				}
				return a.ask(ctx, "请先在 v2rayN 配置此 IPv4 /32 的 UDP 直连并检查 STUN 规则。\n旧地址  "+old+"\n我已更新规则，同意继续", ip)
			},
		})
		paired := a.client.Paired()
		a.Lock()
		defer a.Unlock()
		a.v.Paired = paired
		a.cancel = nil
		a.v.Running = false
		a.v.Paused = false
		a.v.Stopping = false
		a.v.Status = link.Status{}
		a.v.Upload = 0
		a.v.Download = 0
		a.clearCode()
		if ctx.Err() == nil && err != nil {
			a.v.Error = err.Error()
		}
		a.history("会话已停止")
		if next := a.nextPair; next != nil {
			a.nextPair = nil
			if err := a.replacePair(*next); err != nil {
				a.v.Error = err.Error()
			}
		}
	}()
	return nil
}

func (a *app) persist() {
	if err := save(filepath.Join(a.path, "traffic.json"), a.v.totals); err != nil {
		a.v.Error = "无法保存流量统计"
	}
}

func (a *app) snapshot(now time.Time) view {
	a.Lock()
	defer a.Unlock()
	if now.After(a.expires) {
		a.clearCode()
	}
	a.v.Seconds = 0
	if !a.v.Since.IsZero() {
		a.v.Seconds = int(now.Sub(a.v.Since).Seconds())
	}
	if a.measured.IsZero() {
		a.measured = now
	}
	if sec := now.Sub(a.measured).Seconds(); sec >= 1 {
		a.v.Encoded = float64(a.encoded.Swap(0)) * 8 / 1000 / sec
		a.measured = now
	}
	a.v.totals.add(now, 0)
	return a.v
}
