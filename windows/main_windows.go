package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"audiolink/windows/audio"
	"github.com/jchv/go-webview2/pkg/edge"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

//go:embed ui.html
var page string
var wide = windows.StringToUTF16Ptr

type command struct {
	Token, Action, Prompt string
	Config                settings
}

func (a *app) handle(c command) error {
	a.Lock()
	defer a.Unlock()
	a.v.Error = ""
	switch c.Action {
	case "save", "start", "pair":
		if err := a.configure(c.Config); err != nil {
			return err
		}
		if c.Action != "save" {
			return a.start(c.Action == "pair")
		}
		a.history("已保存设置")
	case "pause":
		if a.v.Running && !a.v.Stopping {
			a.v.Paused = !a.v.Paused
			if a.v.Paused && a.stopCapture != nil {
				a.stopCapture()
			}
		}
	case "stop":
		a.nextPair = nil
		if a.cancel != nil {
			a.v.Stopping = true
			a.cancel()
		}
		a.clearCode()
	case "replacePair":
		if a.cancel != nil {
			a.nextPair = &c.Config
			a.v.Stopping = true
			a.cancel()
			return nil
		}
		return a.replacePair(c.Config)
	case "yes", "no":
		if a.answer != nil && c.Prompt == a.v.Prompt {
			select {
			case a.answer <- c.Action == "yes":
			default:
			}
		}
	case "revoke":
		if a.v.Running {
			return errors.New("请先停止发送")
		}
		if err := a.client.Revoke(); err != nil {
			return err
		}
		a.v.Paired = ""
		a.clearCode()
		a.history("已取消配对")
	}
	return nil
}

func alert(msg string) { win.MessageBox(0, wide(msg), wide("AudioLink"), win.MB_ICONERROR) }

const (
	trayEvent    = win.WM_APP + 1
	restoreEvent = win.WM_APP + 2
	exitEvent    = win.WM_APP + 3
)

func main() {
	runtime.LockOSThread()
	class := wide("AudioLink.Desktop.Main")
	mutex, err := windows.CreateMutex(nil, false, wide(`Local\AudioLink.Desktop`))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h := win.FindWindow(class, nil); h != 0 {
			win.PostMessage(h, restoreEvent, 0, 0)
		}
		return
	}
	if err != nil {
		alert(err.Error())
		return
	}
	defer windows.CloseHandle(mutex)
	if err = windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, windows.Errno(1)) {
		alert(err.Error())
		return
	}
	defer windows.CoUninitialize()
	base, err := os.UserConfigDir()
	if err != nil {
		alert(err.Error())
		return
	}
	a, err := openApp(filepath.Join(base, "AudioLink"))
	if err != nil {
		alert(err.Error())
		return
	}
	web := edge.NewChromium()
	web.DataPath = filepath.Join(os.Getenv("LOCALAPPDATA"), "AudioLink", "WebView")
	web.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
	var ready, loaded, tray bool
	var trayData win.NOTIFYICONDATA
	taskbar := win.RegisterWindowMessage(wide("TaskbarCreated"))
	token := rand.Text()
	emit := func(method string, value any) {
		b, err := json.Marshal(value)
		if err == nil {
			web.Eval("window.dispatch" + token + "?.('" + method + "'," + string(b) + ")")
		}
	}
	lastSave := time.Now()
	wndProc := func(hwnd win.HWND, msg uint32, wp, lp uintptr) uintptr {
		switch msg {
		case win.WM_CLOSE, exitEvent:
			a.Lock()
			a.nextPair = nil
			if a.cancel != nil {
				a.cancel()
			}
			a.Unlock()
			win.DestroyWindow(hwnd)
			return 0
		case win.WM_DESTROY:
			win.PostQuitMessage(0)
			return 0
		case win.WM_SHOWWINDOW:
			if ready {
				if wp != 0 {
					web.Resize()
					_ = web.Show()
				} else {
					_ = web.Hide()
				}
			}
		case win.WM_SIZE:
			if ready {
				if wp == 1 /* SIZE_MINIMIZED */ && tray {
					win.ShowWindow(hwnd, win.SW_HIDE)
				}
				web.Resize()
			}
		case win.WM_MOVE:
			if ready {
				_ = web.NotifyParentWindowPositionChanged()
			}
		case taskbar:
			if ready {
				tray = win.Shell_NotifyIcon(win.NIM_ADD, &trayData)
				if !tray {
					win.ShowWindow(hwnd, win.SW_RESTORE)
				}
			}
		case trayEvent:
			if lp != win.WM_LBUTTONUP && lp != win.WM_RBUTTONUP {
				return 0
			}
			fallthrough
		case restoreEvent:
			win.ShowWindow(hwnd, win.SW_RESTORE)
			win.SetForegroundWindow(hwnd)
			if ready {
				web.Resize()
				_ = web.Show()
				web.Focus()
			}
			return 0
		case win.WM_TIMER:
			if loaded {
				now := time.Now()
				if win.IsWindowVisible(hwnd) {
					emit("state", a.snapshot(now))
				}
				if now.Sub(lastSave) >= time.Minute {
					a.Lock()
					if a.v.Running {
						a.persist()
					}
					a.Unlock()
					lastSave = now
				}
			}
			return 0
		}
		return win.DefWindowProc(hwnd, msg, wp, lp)
	}
	icon := waveformIcon()
	if icon == 0 {
		icon = win.LoadIcon(0, win.MAKEINTRESOURCE(win.IDI_APPLICATION))
	} else {
		defer win.DestroyIcon(icon)
	}
	wc := win.WNDCLASSEX{HInstance: win.GetModuleHandle(nil), HIcon: icon, HIconSm: icon, LpszClassName: class, LpfnWndProc: windows.NewCallback(wndProc)}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		alert("窗口注册失败")
		return
	}
	sw, sh := win.GetSystemMetrics(win.SM_CXSCREEN), win.GetSystemMetrics(win.SM_CYSCREEN)
	width, height := min(sw, 820), min(sh-56, 835)
	hwnd := win.CreateWindowEx(0, class, wide("AudioLink"), win.WS_OVERLAPPEDWINDOW, (sw-width)/2, (sh-height)/2, width, height, 0, 0, wc.HInstance, nil)
	if hwnd == 0 {
		alert("无法创建窗口")
		return
	}
	a.show = func() { win.PostMessage(hwnd, restoreEvent, 0, 0) }
	// WebView2 inherits initial visibility from its host. A hidden controller
	// can still execute JavaScript and exchange messages without ever painting.
	startHidden := len(os.Args) > 1 && os.Args[1] == "--tray"
	if !startHidden {
		win.ShowWindow(hwnd, win.SW_SHOW)
		win.UpdateWindow(hwnd)
	}
	if !web.Embed(uintptr(hwnd)) {
		alert("请安装 Microsoft Edge WebView2 运行时")
		return
	}
	opt, err := web.GetSettings()
	if err != nil {
		alert(err.Error())
		return
	}
	opt.PutAreDevToolsEnabled(false)
	opt.PutAreDefaultContextMenusEnabled(false)
	opt.PutAreHostObjectsAllowed(false)
	// The application lives in memory. Block external requests, including dropped URLs.
	web.WebResourceRequestedCallback = func(_ *edge.ICoreWebView2WebResourceRequest, args *edge.ICoreWebView2WebResourceRequestedEventArgs) {
		response, err := web.Environment().CreateWebResourceResponse(nil, 403, "Forbidden", "")
		if err == nil {
			_ = args.PutResponse(response)
		}
	}
	web.AddWebResourceRequestedFilter("*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL)
	web.MessageCallback = func(raw string) {
		var c command
		if len(raw) > 16384 || json.Unmarshal([]byte(raw), &c) != nil || c.Token != token {
			return
		}
		switch c.Action {
		case "quit":
			win.PostMessage(hwnd, exitEvent, 0, 0)
			return
		case "init", "devices":
			if c.Action == "init" {
				emit("settings", a.cfg)
				loaded = true
			}
			ds, err := audio.Devices()
			if err != nil {
				a.Lock()
				a.v.Error = err.Error()
				a.Unlock()
			}
			emit("devices", ds)
		default:
			if err := a.handle(c); err != nil {
				a.Lock()
				a.v.Error = err.Error()
				a.Unlock()
			}
		}
		emit("state", a.snapshot(time.Now()))
	}
	ready = true
	trayData = win.NOTIFYICONDATA{HWnd: hwnd, UID: 1, UFlags: win.NIF_MESSAGE | win.NIF_ICON | win.NIF_TIP, UCallbackMessage: trayEvent, HIcon: icon}
	trayData.CbSize = uint32(unsafe.Sizeof(trayData))
	copy(trayData.SzTip[:], windows.StringToUTF16("AudioLink · 点击打开"))
	tray = win.Shell_NotifyIcon(win.NIM_ADD, &trayData)
	defer win.Shell_NotifyIcon(win.NIM_DELETE, &trayData)
	web.Resize()
	web.NavigateToString(strings.ReplaceAll(page, "__TOKEN__", token))
	if !tray || !startHidden {
		win.ShowWindow(hwnd, win.SW_SHOW)
		_ = web.Show()
	} else {
		_ = web.Hide()
	}
	if a.cfg.Auto && a.v.Paired != "" {
		a.Lock()
		if err := a.start(false); err != nil {
			a.v.Error = err.Error()
		}
		a.Unlock()
	}
	win.SetTimer(hwnd, 1, 500, 0)
	var msg win.MSG
	for win.GetMessage(&msg, 0, 0, 0) > 0 {
		win.TranslateMessage(&msg)
		win.DispatchMessage(&msg)
	}
	a.Lock()
	a.nextPair = nil
	if a.cancel != nil {
		a.cancel()
	}
	done := a.sessionDone
	a.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	a.Lock()
	a.persist()
	a.Unlock()
	runtime.KeepAlive(web)
}
