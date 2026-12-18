package appui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// TrayIcon renders the tray/menu-bar icon (blue disc with the
// Polaris cross) as PNG bytes, generated in code so no asset
// files are needed.
func TrayIcon() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	blue := color.RGBA{0, 113, 227, 255}
	white := color.RGBA{255, 255, 255, 255}
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			dx, dy := x-32, y-32
			if dx*dx+dy*dy <= 30*30 {
				img.Set(x, y, blue)
			}
		}
	}
	for i := -3; i <= 3; i++ {
		img.Set(32+i, 32, white)
		img.Set(32, 32+i, white)
		img.Set(32+i, 32+1, white)
		img.Set(32+1, 32+i, white)
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
