// Package audio reads only render endpoints in WASAPI shared loopback mode.
package audio

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

type Device struct{ ID, Name string }

type Config struct {
	DLL, Device string
	Bitrate     int
	FEC, DTX    bool
	ShortFrames bool
	// Target lowers the bitrate during sustained packet loss.
	Target func() int
	Report func(string)
	Meter  func(int)
}

func withCOM(f func(*wca.IMMDeviceEnumerator) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		var hr *ole.OleError
		if !errors.As(err, &hr) || hr.Code() != 1 {
			return err
		}
	}
	defer ole.CoUninitialize()
	var e *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &e); err != nil {
		return err
	}
	defer e.Release()
	return f(e)
}

func iterate(e *wca.IMMDeviceEnumerator, visit func(*wca.IMMDevice, string) bool) error {
	var list *wca.IMMDeviceCollection
	if err := e.EnumAudioEndpoints(wca.ERender, wca.DEVICE_STATE_ACTIVE, &list); err != nil {
		return err
	}
	defer list.Release()
	var count uint32
	if err := list.GetCount(&count); err != nil {
		return err
	}
	for i := uint32(0); i < count; i++ {
		var dev *wca.IMMDevice
		if err := list.Item(i, &dev); err != nil {
			continue
		}
		var id string
		stop := dev.GetId(&id) == nil && visit(dev, id)
		dev.Release()
		if stop {
			break
		}
	}
	return nil
}

func Devices() ([]Device, error) {
	var ds []Device
	err := withCOM(func(e *wca.IMMDeviceEnumerator) error {
		return iterate(e, func(dev *wca.IMMDevice, id string) bool {
			var ps *wca.IPropertyStore
			name := id
			if dev.OpenPropertyStore(wca.STGM_READ, &ps) == nil {
				defer ps.Release()
				var v wca.PROPVARIANT
				if ps.GetValue(&wca.PKEY_Device_FriendlyName, &v) == nil && v.VT == ole.VT_LPWSTR && v.Val != 0 {
					name = v.String()
				}
			}
			ds = append(ds, Device{id, name})
			return false
		})
	})
	return ds, err
}

func endpoint(e *wca.IMMDeviceEnumerator, id string) (dev *wca.IMMDevice, err error) {
	if id == "" {
		err = e.GetDefaultAudioEndpoint(wca.ERender, wca.EMultimedia, &dev)
		return
	}
	err = iterate(e, func(d *wca.IMMDevice, s string) bool {
		if s != id {
			return false
		}
		d.AddRef()
		dev = d
		return true
	})
	if err == nil && dev == nil {
		err = errors.New("所选输出设备不可用")
	}
	return
}

var changed = errors.New("默认设备已切换")

type sendError struct{ error }
type Send func([]byte, time.Duration) error

func (c Config) Run(ctx context.Context, send Send) error {
	enc, err := openEncoder(c.DLL, c.Bitrate, c.FEC, c.DTX)
	if err != nil {
		return err
	}
	defer enc.close()
	for ctx.Err() == nil {
		err = withCOM(func(e *wca.IMMDeviceEnumerator) error { return c.capture(ctx, e, enc, send) })
		if x, ok := err.(sendError); ok {
			return x.error
		}
		if ctx.Err() != nil {
			break
		}
		if err == changed {
			continue
		}
		c.Report(fmt.Sprintf("音频设备异常，2 秒后重试 · %v", err))
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

func (c Config) capture(ctx context.Context, e *wca.IMMDeviceEnumerator, enc *encoder, send Send) error {
	dev, err := endpoint(e, c.Device)
	if err != nil {
		return err
	}
	defer dev.Release()
	var id string
	if err := dev.GetId(&id); err != nil {
		return err
	}
	var client *wca.IAudioClient
	// go-wca v0.3.0 passes a pointer for dwClsCtx. Call the ABI directly for this method.
	hr, _, _ := syscall.SyscallN(dev.VTable().Activate, uintptr(unsafe.Pointer(dev)), uintptr(unsafe.Pointer(wca.IID_IAudioClient)), wca.CLSCTX_ALL, 0, uintptr(unsafe.Pointer(&client)))
	if hr != 0 {
		return ole.NewError(hr)
	}
	defer client.Release()
	// Request signed stereo PCM. Windows performs channel mapping and rate conversion.
	format := wca.WAVEFORMATEX{WFormatTag: wca.WAVE_FORMAT_PCM, NChannels: 2, NSamplesPerSec: 48000, NAvgBytesPerSec: 192000, NBlockAlign: 4, WBitsPerSample: 16}
	flags := uint32(wca.AUDCLNT_STREAMFLAGS_LOOPBACK | wca.AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM | wca.AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY)
	if err = client.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, flags, 800000, 0, &format, nil); err != nil {
		return err
	}
	var reader *wca.IAudioCaptureClient
	if err = client.GetService(wca.IID_IAudioCaptureClient, &reader); err != nil {
		return err
	}
	defer reader.Release()
	if err = client.Start(); err != nil {
		return err
	}
	defer client.Stop()
	samples := frame
	if c.ShortFrames {
		samples /= 2
	}
	duration := time.Second * time.Duration(samples) / 48000
	c.Report(fmt.Sprintf("已采集 · WASAPI 48 kHz 双声道 · %d ms", duration.Milliseconds()))
	poll := time.NewTicker(5 * time.Millisecond)
	check := time.NewTicker(time.Second)
	defer poll.Stop()
	defer check.Stop()
	buf := make([]int16, samples*2)
	var pending int
	var packet []int16
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-check.C:
			if c.Device == "" {
				now, err := endpoint(e, "")
				if err != nil {
					return err
				}
				var current string
				err = now.GetId(&current)
				now.Release()
				if err != nil {
					return err
				}
				if current != id {
					return changed
				}
			}
			if c.Target != nil {
				if err := enc.control(4002, c.Target()); err != nil {
					return err
				}
			}
		case <-poll.C:
			// Drain short driver packets on each tick, with a bound so that
			// cancellation and endpoint checks remain responsive.
			for i := 0; i < 8; i++ {
				var n, flags uint32
				if err = reader.GetNextPacketSize(&n); err != nil {
					return err
				}
				if n == 0 {
					break
				}
				var data *byte
				if err = reader.GetBuffer(&data, &n, &flags, nil, nil); err != nil {
					return err
				}
				if flags&wca.AUDCLNT_BUFFERFLAGS_DATA_DISCONTINUITY != 0 {
					pending = 0
				}
				if cap(packet) < int(n)*2 {
					packet = make([]int16, int(n)*2)
				}
				packet = packet[:int(n)*2]
				if flags&wca.AUDCLNT_BUFFERFLAGS_SILENT != 0 || data == nil {
					clear(packet)
				} else {
					copy(packet, unsafe.Slice((*int16)(unsafe.Pointer(data)), int(n)*2))
				}
				if err = reader.ReleaseBuffer(n); err != nil {
					return err
				}
				for rest := packet; len(rest) > 0; {
					copied := copy(buf[pending:], rest)
					rest = rest[copied:]
					pending += copied
					if pending < len(buf) {
						continue
					}
					pending = 0
					b, err := enc.packet(buf)
					if err != nil {
						return err
					}
					if ctx.Err() != nil {
						return ctx.Err()
					}
					if c.DTX && len(b) <= 2 {
						b = nil
					}
					if err = send(b, duration); err != nil {
						return sendError{err}
					}
					if c.Meter != nil {
						c.Meter(len(b))
					}
				}
			}
		}
	}
}
