package window

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"runtime"
	"sync"

	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

// ohtty draws its own title rows on every platform (TitleBarHidden). macOS
// keeps its traffic lights over them; elsewhere the window is frameless:
// windowControls draws the window buttons and Tango resizes the window from
// its edges.

// systemTrafficLights reports whether the system draws the window buttons
// over the title rows (macOS), which then leave room for them.
func systemTrafficLights() bool { return runtime.GOOS == "darwin" }

// titleDragArea fills the empty part of a title row: pressing it moves the
// window and a double click maximizes or restores it (ui.TitleBar).
func titleDragArea(c *ui.Context, height float32) { titleDragAreaWith(c, height, nil) }

// titleDragAreaWith is titleDragArea starting with lead, which stays part
// of the drag area.
func titleDragAreaWith(c *ui.Context, height float32, lead func()) {
	ui.ConfigProvider(c).Components(theme.Components{TitleBar: theme.TitleBarToken{
		Height: height, Bg: theme.Transparent, BorderColor: theme.Transparent,
		PaddingInline: theme.ZeroPx, Gap: theme.ZeroPx,
	}}).Body(func() {
		bar := ui.TitleBar(c).Controls(ui.WindowControlsNone).Layout(layout.Grow(1), layout.MinW(0))
		if lead != nil {
			bar.Menu(lead)
		}
	})
}

//go:embed app_icon.png
var appIconPNG []byte

var appIcon = sync.OnceValue(func() image.Image {
	img, err := png.Decode(bytes.NewReader(appIconPNG))
	if err != nil {
		panic(err)
	}
	return img
})

// appBrand shows the app's icon, and its name when there is room, start
// points from the row's start, where macOS draws its traffic lights, so a
// frameless window's sidebar does not start with an empty corner.
func appBrand(c *ui.Context, name bool, start float32) {
	ui.Row(c, func() {
		ui.Image(c, appIcon()).Size(20, 20).Radius(5).Alt("ohtty")
		if name {
			ui.Text(c, "ohtty").Weight(text.Semibold).NoWrap()
		}
	}, layout.Middle(), layout.Gap(8), layout.Padding(geom.Insets{Left: start}))
}

// drawsWindowControls reports whether the title row ends with the window
// buttons: the window is frameless and has no system buttons. Pages drawn
// without a window frame (tests, previews) draw none.
func drawsWindowControls(c *ui.Context) bool {
	f, ok := c.Window().(ui.WindowFrame)
	if !ok {
		return false
	}
	info := f.FrameInfo()
	return !info.SystemTitleBar && !info.SystemButtons
}

// windowControls ends a title row with the minimize, maximize and close
// buttons of a frameless window.
func windowControls(c *ui.Context, height float32) {
	if drawsWindowControls(c) {
		ui.WindowControls(c).Height(height)
	}
}

// titleRowEnd is the end padding of a title row: the window buttons sit in
// the window's corner.
func titleRowEnd(c *ui.Context) float32 {
	if drawsWindowControls(c) {
		return 0
	}
	return 8
}
