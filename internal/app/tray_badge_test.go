package app

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestTrayIconWithCount(t *testing.T) {
	if got := trayIconWithCount(trayIcon, 0); !bytes.Equal(got, trayIcon) {
		t.Fatal("a zero count changed the icon")
	}
	for _, count := range []int{3, 12} {
		data := trayIconWithCount(trayIcon, count)
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		b := img.Bounds()
		red := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if r, g, _, a := img.At(x, y).RGBA(); a > 0xf000 && r > 0xd000 && g < 0x5000 {
					red++
				}
			}
		}
		if red < b.Dx() {
			t.Fatalf("count %d drew %d red pixels", count, red)
		}
		if dir := os.Getenv("OHTTY_EVIDENCE"); dir != "" {
			_ = os.WriteFile(filepath.Join(dir, "tray-"+strconv.Itoa(count)+".png"), data, 0600)
		}
	}
}
