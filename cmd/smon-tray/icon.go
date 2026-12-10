package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// icon draws the tray icon: a monitor, its screen grey when idle and lit
// when smon is sharing, with a dot when a device is watching.
func icon(active, watched bool) []byte {
	const s = 64
	img := image.NewNRGBA(image.Rect(0, 0, s, s))
	fill := func(x0, y0, x1, y1 int, c color.NRGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	frame := color.NRGBA{0xe8, 0xea, 0xed, 0xff}
	screen := color.NRGBA{0x5f, 0x63, 0x68, 0xff}
	if active {
		screen = color.NRGBA{0x3b, 0x82, 0xf6, 0xff}
	}
	fill(4, 8, 60, 46, frame)   // bezel
	fill(8, 12, 56, 42, screen) // screen
	fill(28, 46, 36, 54, frame) // stand
	fill(18, 54, 46, 58, frame) // foot
	if watched {
		fill(44, 0, 64, 20, color.NRGBA{0x22, 0xc5, 0x5e, 0xff})
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
