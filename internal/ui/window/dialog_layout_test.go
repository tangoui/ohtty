package window

import (
	"fmt"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/input"
)

func TestCommandPaletteResizesWhileOpen(t *testing.T) {
	w := &Window{paletteOpen: true}
	for i := range 45 {
		w.state.Sessions = append(w.state.Sessions, model.Session{
			ID: fmt.Sprint(i), Name: fmt.Sprintf("Project %02d", i), Dir: "/projects/example",
		})
	}
	driver := ui.NewDriver(w.commandPalette, ui.DriverOptions{
		Width: 900, Height: 600, Theme: workspaceTheme(false, nil), Accessibility: true,
	})
	for _, size := range []struct{ width, height, dialogWidth float32 }{
		{900, 600, 522}, {1440, 900, 835.2}, {2560, 1440, 960}, {420, 350, 388},
	} {
		driver.Resize(size.width, size.height)
		driver.Settle()
		dialog, ok := driver.A11yFind(a11y.RoleDialog, "命令面板")
		if !ok {
			t.Fatal("command palette closed during resize")
		}
		bounds := dialog.Bounds
		if want := size.height * .12; bounds.Y < want-.5 || bounds.Y > want+.5 {
			t.Errorf("window %.0fx%.0f: dialog top %.1f, want %.1f", size.width, size.height, bounds.Y, want)
		}
		if bounds.W < size.dialogWidth-0.5 || bounds.W > size.dialogWidth+0.5 {
			t.Errorf("window %.0fx%.0f: dialog width %.1f, want %.1f", size.width, size.height, bounds.W, size.dialogWidth)
		}
		if bounds.X < 15.5 || bounds.X+bounds.W > size.width-15.5 || bounds.Y < 15.5 ||
			bounds.Y+bounds.H > size.height-15.5 || bounds.H > size.height*0.74+0.5 {
			t.Errorf("window %.0fx%.0f: dialog exceeds viewport budget: %+v", size.width, size.height, bounds)
		}
	}
	driver.Key(input.KeyEnd, 0)
	driver.Settle()
	last, ok := driver.A11yFind(a11y.RoleOption, "Project 44  ·  /projects/example")
	if !ok || !last.States.Has(a11y.Selected) || last.States.Has(a11y.Offscreen) {
		t.Fatalf("keyboard navigation did not reveal the last result: %+v", last)
	}
}

func TestPanelSizing(t *testing.T) {
	for _, test := range []struct {
		name           string
		width          panelWidth
		viewport, want float32
	}{
		{"chooser minimum", chooserWidth, 640, 520},
		{"chooser maximum", chooserWidth, 2560, 960},
		{"insufficient space", chooserWidth, 300, 268},
		{"confirmation stays compact", confirmWidth, 900, 350},
		{"confirmation grows", confirmWidth, 1440, 547.2},
		{"drawer grows", drawerWidth, 1440, 604.8},
		{"drawer maximum", drawerWidth, 2560, 780},
	} {
		if got := test.width.fit(test.viewport); got < test.want-0.01 || got > test.want+0.01 {
			t.Errorf("%s: got %.2f, want %.2f", test.name, got, test.want)
		}
	}
	for _, test := range []struct{ viewport, chrome, want float32 }{
		{600, 0, 444}, {900, 100, 566}, {100, 40, 28}, {50, 50, 1},
	} {
		if got := panelBodyHeight(test.viewport, test.chrome); got < test.want-0.01 || got > test.want+0.01 {
			t.Errorf("height %.0f with %.0f reserved: got %.2f, want %.2f", test.viewport, test.chrome, got, test.want)
		}
	}
}
