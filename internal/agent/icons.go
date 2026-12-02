package agent

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

//go:embed assets/icons/*.png
var iconFiles embed.FS

var iconImages sync.Map // asset filename -> decoded image.Image

// BrandIcon describes the artwork and letter fallback for an agent.
type BrandIcon struct {
	Initial string
	asset   string
}

// Icon returns a mark for an agent ID, including a letter for IDs without
// embedded artwork.
func Icon(id ID) BrandIcon {
	label := string(id)
	if descriptor, ok := Lookup(id); ok {
		label = descriptor.Name
	}
	initial, _ := utf8.DecodeRuneInString(label)
	if label == "" {
		initial = '?'
	}
	return BrandIcon{Initial: string(unicode.ToUpper(initial)), asset: iconAssets[id]}
}

func (mark BrandIcon) filename(dark bool, scale int) string {
	appearance := "light"
	if dark {
		appearance = "dark"
	}
	return fmt.Sprintf("assets/icons/%s-%s@%dx.png", mark.asset, appearance, min(max(scale, 1), 3))
}

// PNG returns a copy of the themed artwork for native surfaces that take PNG
// bytes. A nil result indicates that the caller should display Initial.
func (mark BrandIcon) PNG(dark bool, scale int) []byte {
	if mark.asset == "" {
		return nil
	}
	data, _ := iconFiles.ReadFile(mark.filename(dark, scale))
	return data
}

// Image returns the shared, immutable decoded artwork, or nil for a fallback.
func (mark BrandIcon) Image(dark bool, scale int) image.Image {
	if mark.asset == "" {
		return nil
	}
	key := mark.filename(dark, scale)
	if cached, ok := iconImages.Load(key); ok {
		return cached.(image.Image)
	}
	data, err := iconFiles.ReadFile(key)
	if err != nil {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	cached, _ := iconImages.LoadOrStore(key, img)
	return cached.(image.Image)
}

// MenuPNG provides a 1x mark for a native menu, drawing the letter fallback
// when an agent has no embedded artwork.
func (mark BrandIcon) MenuPNG(dark bool) []byte {
	if data := mark.PNG(dark, 1); data != nil {
		return data
	}
	bg, fg := color.NRGBA{R: 242, G: 242, B: 243, A: 255}, color.NRGBA{R: 34, G: 36, B: 42, A: 255}
	if dark {
		bg, fg = color.NRGBA{R: 48, G: 48, B: 53, A: 255}, color.NRGBA{R: 244, G: 244, B: 245, A: 255}
	}
	img := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	for y := range 24 {
		for x := range 24 {
			dx, dy := max(0, 5-x, x-18), max(0, 5-y, y-18)
			if dx*dx+dy*dy < 36 {
				img.SetNRGBA(x, y, bg)
			}
		}
	}
	drawer := font.Drawer{Dst: img, Src: image.NewUniform(fg), Face: basicfont.Face7x13}
	bounds, _ := drawer.BoundString(mark.Initial)
	drawer.Dot = fixed.Point26_6{
		X: fixed.I(12) - (bounds.Min.X+bounds.Max.X)/2,
		Y: fixed.I(12) - (bounds.Min.Y+bounds.Max.Y)/2,
	}
	drawer.DrawString(mark.Initial)
	var data bytes.Buffer
	_ = png.Encode(&data, img)
	return data.Bytes()
}
