package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// CreateIconFromResourceEx accepts a PNG image on supported Windows versions.
// The waveform matches the mark in the embedded page.
func waveformIcon() win.HICON {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := -32; y < 32; y++ {
		for x := -32; x < 32; x++ {
			dx, dy := max(0, x-14, -14-x), max(0, y-14, -14-y)
			if dx*dx+dy*dy > 17*17 {
				continue
			}
			pixel := color.RGBA{0, 107, 96, 255}
			for i, h := range []int{4, 12, 20, 10, 4} {
				bx := x - (i-2)*11
				by := max(0, y-h, -h-y)
				if bx*bx+by*by <= 9 {
					pixel = color.RGBA{224, 255, 249, 255}
				}
			}
			img.SetRGBA(x+32, y+32, pixel)
		}
	}
	var b bytes.Buffer
	if png.Encode(&b, img) != nil {
		return 0
	}
	icon, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("CreateIconFromResourceEx").Call(
		uintptr(unsafe.Pointer(&b.Bytes()[0])), uintptr(b.Len()), 1, 0x30000, 32, 32, 0)
	return win.HICON(icon)
}
