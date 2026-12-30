package main

import (
	"audiolink/windows/link"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTraffic(t *testing.T) {
	var a app
	now := time.Now()
	a.status(link.Status{Since: now, Sent: 1200, Received: 500})
	a.status(link.Status{Since: now, Sent: 2500, Received: 900})
	a.status(link.Status{Since: now.Add(time.Second), Sent: 100, Received: 200})
	if a.v.Today != 3700 || a.v.Monthly != 3700 {
		t.Fatal(a.v.totals)
	}
	a.v.totals.add(now.AddDate(0, 1, 0), 1)
	if a.v.Today != 1 || a.v.Monthly != 1 {
		t.Fatal("failed calendar rollover")
	}
}

// Run only in a separate process with an isolated profile. Test a complete
// JS -> Go -> JS round trip and a local settings update, without connecting.
func TestWebView(t *testing.T) {
	switch os.Getenv("AUDIOLINK_TEST_UI") {
	case "1":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		dir := t.TempDir()
		// WebView2 workers finish profile writes after the host exits.
		defer func() {
			for i := 0; i < 40; i++ {
				time.Sleep(150 * time.Millisecond)
				if os.RemoveAll(filepath.Join(dir, "AudioLink", "WebView")) == nil {
					return
				}
			}
		}()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWebView$")
		cmd.Env = append(os.Environ(), "APPDATA="+dir, "LOCALAPPDATA="+dir, "AUDIOLINK_TEST_UI=child")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("UI failed: %v %s", err, b)
		}
		b, err := os.ReadFile(filepath.Join(dir, "AudioLink", "settings.json"))
		if err != nil || !strings.Contains(string(b), "128000") {
			t.Fatal("UI did not save settings", err)
		}
	case "child":
		if os.Getenv("APPDATA") != os.Getenv("LOCALAPPDATA") {
			t.Fatal("requires isolated test profile")
		}
		os.Args = []string{"AudioLink", "--tray"}
		page = strings.Replace(page, "command('init');", `
 let ran=false;
 const old=render;
 render=v=>{
 old(v);
 if(!ran&&$('state').textContent.includes('Android')&&$('DTX').checked){
 ran=true;
 $('Bitrate').value=128000;
 command('save');
 } else if(ran&&$('history').textContent.includes('已保存设置')){command('quit')}
 };
 command('init');`, 1)
		main()
	default:
		t.Skip("opt-in Windows GUI smoke test")
	}
}
