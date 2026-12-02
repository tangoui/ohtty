package agent

import (
	"bytes"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func TestCatalogIcons(t *testing.T) {
	withoutMark := map[ID]string{
		"aug": "A", "droid": "F", "prime-agent": "P", "crush": "C", "freebuff": "F",
	}
	for _, descriptor := range Catalog() {
		t.Run(string(descriptor.ID), func(t *testing.T) {
			mark := Icon(descriptor.ID)
			if want, fallback := withoutMark[descriptor.ID]; fallback {
				if mark.Initial != want || mark.Image(false, 1) != nil || mark.Image(true, 1) != nil {
					t.Errorf("expected letter fallback %q, got %q", want, mark.Initial)
				}
				return
			}
			for _, dark := range []bool{false, true} {
				for scale := 1; scale <= 3; scale++ {
					config, err := png.DecodeConfig(bytes.NewReader(mark.PNG(dark, scale)))
					if err != nil {
						t.Fatalf("theme dark=%t scale=%d: %v", dark, scale, err)
					}
					if config.Width != 24*scale || config.Height != 24*scale {
						t.Fatalf("theme dark=%t scale=%d: dimensions %d x %d", dark, scale, config.Width, config.Height)
					}
					img := mark.Image(dark, scale)
					if img == nil || img.Bounds().Dx() != config.Width || img.Bounds().Dy() != config.Height {
						t.Fatalf("theme dark=%t scale=%d: image could not be loaded", dark, scale)
					}
				}
			}
		})
	}
}

func TestIconFallbackAndVariants(t *testing.T) {
	if mark := Icon("future-agent"); mark.Initial != "F" || mark.Image(false, 1) != nil {
		t.Errorf("unknown agent did not receive a letter fallback: %q", mark.Initial)
	}
	for _, id := range []ID{"copilot", "pi", "opencode"} {
		mark := Icon(id)
		if light, dark := mark.PNG(false, 2), mark.PNG(true, 2); len(light) == 0 || bytes.Equal(light, dark) {
			t.Errorf("%s needs distinct light and dark artwork", id)
		}
	}
	if !bytes.Equal(Icon("claude").PNG(false, 2), Icon("claude-agent-teams").PNG(false, 2)) {
		t.Error("Claude Agent Teams should use the Claude Code mark")
	}
}

func TestMenuIconForMissingArtwork(t *testing.T) {
	for _, dark := range []bool{false, true} {
		img, err := png.Decode(bytes.NewReader(Icon("freebuff").MenuPNG(dark)))
		if err != nil {
			t.Fatal(err)
		}
		background := img.At(3, 12)
		ink := 0
		for y := 6; y < 18; y++ {
			for x := 6; x < 18; x++ {
				if img.At(x, y) != background {
					ink++
				}
			}
		}
		if ink < 8 {
			t.Errorf("dark=%t: missing fallback letter on menu icon", dark)
		}
	}
}

func TestDarkIconArtworkHasContrast(t *testing.T) {
	for _, id := range []ID{"kimi", "qwen-code", "copilot"} {
		img := Icon(id).Image(true, 3)
		background := luminance(img.At(6, 36))
		visible := 0
		for y := 14; y < 58; y++ {
			for x := 14; x < 58; x++ {
				ink := luminance(img.At(x, y))
				if (max(ink, background)+0.05)/(min(ink, background)+0.05) >= 3 {
					visible++
				}
			}
		}
		if visible < 150 {
			t.Errorf("%s has only %d pixels at 3:1 contrast against its dark badge", id, visible)
		}
	}
}

func luminance(pixel color.Color) float64 {
	r, g, b, _ := pixel.RGBA()
	linear := func(value uint32) float64 {
		c := float64(value) / 65535
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}
