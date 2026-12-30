package audio

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/moutend/go-wca/pkg/wca"
	"golang.org/x/sys/windows"
)

func encoderForTest(t *testing.T) *encoder {
	path, err := filepath.Abs("../../dist/windows/libopus.dll")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); os.IsNotExist(err) {
		t.Skip("run scripts/build-windows.ps1 to stage DLL")
	}
	enc, err := openEncoder(path, 96000, true, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(enc.close)
	return enc
}

func TestEncode(t *testing.T) {
	e := encoderForTest(t)
	var pcm [frame * 2]int16
	for i := 0; i < frame; i++ {
		pcm[2*i] = int16(16000 * math.Sin(2*math.Pi*440*float64(i)/48000))
		pcm[2*i+1] = -pcm[2*i]
	}
	b, err := e.packet(pcm[:])
	if err != nil || len(b) < 10 {
		t.Fatalf("len=%d %v", len(b), err)
	}
	t.Logf("tone %d bytes", len(b))
	for i := 0; i < 200; i++ {
		b, err = e.packet(make([]int16, frame*2))
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("silence %d bytes", len(b))
	if len(b) > 2 {
		t.Fatal("DTX did not engage")
	}
}

// Play a second of all-zero samples in memory. Render activity triggers
// loopback packets even on a machine with no applications playing sound.
func playSilence() bool {
	const n = 44100 * 2
	wav := make([]byte, 44+n)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], n+36)
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], 44100)
	binary.LittleEndian.PutUint32(wav[28:], n)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], n)
	ok, _, _ := windows.NewLazySystemDLL("winmm.dll").NewProc("PlaySoundW").Call(uintptr(unsafe.Pointer(&wav[0])), 0, 6)
	return ok != 0
}

func TestLocalLoopback(t *testing.T) {
	if os.Getenv("AUDIOLINK_TEST_CAPTURE") != "1" {
		t.Skip("opt-in local endpoint test")
	}
	ds, err := Devices()
	if err != nil || len(ds) == 0 {
		t.Fatal("render endpoints", len(ds), err)
	}
	t.Logf("%d render endpoints", len(ds))
	enc := encoderForTest(t)
	for i, id := range []string{"", ds[0].ID} {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		count := 0
		played := make(chan bool, 1)
		c := Config{Device: id, ShortFrames: i == 0, Report: func(s string) {
			t.Log(s)
			if id == "" {
				go func() { played <- playSilence() }()
			}
		}}
		err = withCOM(func(e *wca.IMMDeviceEnumerator) error {
			return c.capture(ctx, e, enc, func(b []byte, d time.Duration) error {
				if d != []time.Duration{10 * time.Millisecond, 20 * time.Millisecond}[i] {
					t.Errorf("unexpected frame duration %v", d)
				}
				count++
				return nil
			})
		})
		cancel()
		if err != context.DeadlineExceeded {
			t.Fatal(err)
		}
		t.Logf("%d packets discarded", count)
		if id == "" && (!<-played || count < 20) {
			t.Fatal("no loopback data from test playback")
		}
	}
}

func TestOpusDuration(t *testing.T) {
	e := encoderForTest(t)
	getSamples := e.dll.MustFindProc("opus_packet_get_nb_samples")
	for _, n := range []int{480, 960} {
		b, err := e.packet(make([]int16, n*2))
		if err != nil {
			t.Fatal(err)
		}
		got, _, _ := getSamples.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 48000)
		if got != uintptr(n) {
			t.Fatalf("encoded %d, want %d samples", got, n)
		}
	}
	if _, err := e.packet(nil); err == nil {
		t.Fatal("empty PCM accepted")
	}
}
