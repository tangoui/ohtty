package app

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strconv"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// trayIconWithCount draws count on a red disc at the top-right corner of the
// tray icon, for trays that cannot show text beside the icon (Windows,
// Linux). Counts above nine read "9+".
func trayIconWithCount(icon []byte, count int) []byte {
	if count <= 0 {
		return icon
	}
	base, err := png.Decode(bytes.NewReader(icon))
	if err != nil {
		return icon
	}
	bounds := base.Bounds()
	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, bounds, base, bounds.Min, draw.Src)
	size := bounds.Dx()
	label := strconv.Itoa(count)
	if count > 9 {
		label = "9+"
	}
	diameter := size / 2
	width := diameter
	if len(label) > 1 {
		width = size * 3 / 4
	}
	disc := image.Rect(bounds.Max.X-width, bounds.Min.Y, bounds.Max.X, bounds.Min.Y+diameter)
	red := color.RGBA{0xe5, 0x39, 0x35, 0xff}
	radius := float64(diameter) / 2
	for y := disc.Min.Y; y < disc.Max.Y; y++ {
		for x := disc.Min.X; x < disc.Max.X; x++ {
			// A pill: a rectangle with round ends.
			cx := min(max(float64(x)+.5, float64(disc.Min.X)+radius), float64(disc.Max.X)-radius)
			dx, dy := float64(x)+.5-cx, float64(y)+.5-(float64(disc.Min.Y)+radius)
			if dx*dx+dy*dy <= radius*radius {
				canvas.Set(x, y, red)
			}
		}
	}
	face := basicfont.Face7x13
	drawer := font.Drawer{Dst: canvas, Src: image.White, Face: face}
	advance := drawer.MeasureString(label)
	metrics := face.Metrics()
	x := fixed.I(disc.Min.X) + (fixed.I(disc.Dx())-advance)/2
	y := fixed.I(disc.Min.Y) + (fixed.I(disc.Dy())+metrics.Ascent-metrics.Descent)/2
	drawer.Dot = fixed.Point26_6{X: x, Y: y}
	drawer.DrawString(label)
	var out bytes.Buffer
	if png.Encode(&out, canvas) != nil {
		return icon
	}
	return out.Bytes()
}
