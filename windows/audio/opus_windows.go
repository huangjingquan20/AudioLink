package audio

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const frame = 960 // stereo sample pairs per 20 ms, 48 kHz

type encoder struct {
	dll                  *windows.DLL
	handle               uintptr
	encode, ctl, destroy *windows.Proc
	out                  [1150]byte // headroom for RTP, SRTP and extension headers
}

func openEncoder(path string, bitrate int, fec, dtx bool) (*encoder, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(path) || fmt.Sprintf("%x", sha256.Sum256(raw)) != "1b7eb801a17e37bfc4023369e0be10a5fcec51358302dab5754b0487807e96c2" {
		return nil, fmt.Errorf("请使用发行包内的 libopus.dll")
	}
	dll, err := windows.LoadDLL(path)
	if err != nil {
		return nil, err
	}
	e := &encoder{dll: dll}
	create, err := dll.FindProc("opus_encoder_create")
	if err != nil {
		dll.Release()
		return nil, err
	}
	e.encode = dll.MustFindProc("opus_encode")
	e.ctl = dll.MustFindProc("opus_encoder_ctl")
	e.destroy = dll.MustFindProc("opus_encoder_destroy")
	var code int32
	e.handle, _, _ = create.Call(48000, 2, 2049, uintptr(unsafe.Pointer(&code))) // OPUS_APPLICATION_AUDIO
	if code != 0 || e.handle == 0 {
		dll.Release()
		return nil, fmt.Errorf("Opus 初始化失败 %d", code)
	}
	options := map[int]int{4002: bitrate}
	if fec {
		options[4012] = 1
		options[4014] = 10
	}
	if dtx {
		options[4016] = 1
	}
	for k, v := range options {
		if err := e.control(k, v); err != nil {
			e.close()
			return nil, err
		}
	}
	return e, nil
}
func (e *encoder) control(k, v int) error {
	rc, _, _ := e.ctl.Call(e.handle, uintptr(k), uintptr(v))
	if int32(rc) != 0 {
		return fmt.Errorf("Opus 参数 %d 错误 %d", k, int32(rc))
	}
	return nil
}
func (e *encoder) close() { e.destroy.Call(e.handle); e.dll.Release() }
func (e *encoder) packet(pcm []int16) ([]byte, error) {
	if len(pcm) != frame && len(pcm) != 2*frame {
		return nil, fmt.Errorf("Opus 仅支持 10 或 20 ms 双声道输入")
	}
	n, _, _ := e.encode.Call(e.handle, uintptr(unsafe.Pointer(&pcm[0])), uintptr(len(pcm)/2), uintptr(unsafe.Pointer(&e.out)), uintptr(len(e.out)))
	if int32(n) < 0 {
		return nil, fmt.Errorf("Opus 编码失败 %d", int32(n))
	}
	return e.out[:n], nil
}
