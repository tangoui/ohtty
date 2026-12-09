package window

import (
	"image"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/theme"
)

func TestSelectedTabPaintFollowsWorkspaceAndFocus(t *testing.T) {
	for _, dark := range []bool{false, true} {
		th := theme.Shadcn()
		if dark {
			th = theme.Shadcn(theme.Dark())
		}
		tuneWindowTheme(th)
		w := Window{state: model.State{Sessions: []model.Session{
			{ID: "one", ActiveTab: "a", Tabs: []model.Tab{{ID: "a", Name: "one"}, {ID: "b", Name: "two"}}},
			{ID: "other", ActiveTab: "d", Tabs: []model.Tab{{ID: "c", Name: "three"}, {ID: "d", Name: "four"}}},
		}}}
		w.showSession("one")
		driver := ui.NewDriver(func(c *ui.Context) { w.tabbar(c) }, ui.DriverOptions{
			Width: 720, Height: 38, Theme: th, Accessibility: true,
		})
		verify := func(active, inactive string) {
			t.Helper()
			driver.Settle()
			frame := driver.Frame()
			a, aOK := driver.A11yFind(a11y.RoleTab, active)
			b, bOK := driver.A11yFind(a11y.RoleTab, inactive)
			if !aOK || !bOK || !a.States.Has(a11y.Selected) || b.States.Has(a11y.Selected) {
				t.Fatalf("selection for %q and %q is incorrect", active, inactive)
			}
			fill := frame.RGBAAt(int(a.Bounds.X)+8, int(a.Bounds.Y+a.Bounds.H/2))
			background := frame.RGBAAt(int(b.Bounds.X)+8, int(b.Bounds.Y+b.Bounds.H/2))
			if int(fill.R)-int(background.R) < 8 || !dark && fill.R != 255 {
				t.Errorf("dark=%v active tab %q has fill %v against %v", dark, active, fill, background)
			}
		}
		verify("one", "two")
		w.selectTab("b")
		verify("two", "one")
		w.showSession("other")
		verify("four", "three")
		driver.Inject(input.WindowFocus{Focused: false})
		verify("four", "three")
	}
}

func TestTabPillsShareTitlebarPixelCenter(t *testing.T) {
	session := model.Session{ID: "workspace", Name: "Workspace", ActiveTab: "shell", Tabs: []model.Tab{
		{ID: "shell", Kind: model.TerminalTab, Name: "Shell"},
		{ID: "files", Kind: model.FilesTab, Name: "文件"},
		{ID: "long", Kind: model.TerminalTab, Name: strings.Repeat("long tab name ", 10)},
	}}
	w := Window{state: model.State{Sessions: []model.Session{session}}}
	w.view.session, w.view.tab = session.ID, "shell"
	w.loadCurrentTabs()
	driver := ui.NewDriver(func(c *ui.Context) { w.tabbar(c) },
		ui.DriverOptions{Width: 760, Height: 45, Theme: theme.Shadcn(theme.Dark()), Accessibility: true})
	driver.Settle()
	frame := driver.Frame()
	center := float64(workspaceTitleHeight-titleControlBottomInset()) / 2
	for _, name := range []string{"关闭标签 Shell", "全部打开的标签", "新建标签页", "新建标签页选项"} {
		button, ok := driver.A11yFind(a11y.RoleButton, name)
		if !ok || math.Abs(float64(button.Bounds.Y+button.Bounds.H/2)-center) > 1 {
			t.Errorf("titlebar button %q does not share the center", name)
		}
	}
	newTab, ok := driver.A11yFind(a11y.RoleButton, "新建标签页选项")
	if !ok || math.Abs(float64(newTab.Bounds.X+newTab.Bounds.W)-752) > 1 {
		t.Errorf("split button must end 8 points from the right edge: %v", newTab)
	}
	long, ok := driver.A11yFind(a11y.RoleTab, session.Tabs[2].Name)
	if !ok || long.Bounds.W != 180 {
		t.Errorf("long tab should be capped at 180 points: %v", long)
	}
	if _, ok := driver.FindText("Workspace"); ok {
		t.Error("workspace caption is still in the titlebar")
	}
	// Titles mix capitals, ascenders and CJK, so their ink (not the x-height) must
	// share the pill center.
	for _, title := range []string{"Shell", "文件"} {
		tab, ok := driver.A11yFind(a11y.RoleTab, title)
		if !ok {
			t.Fatalf("missing tab %q", title)
		}
		bounds := tab.Bounds
		if bounds.H != 28 || math.Abs(float64(bounds.Y+bounds.H/2)-center) > 1 {
			t.Errorf("tab %q is outside the titlebar center: %+v", title, bounds)
		}
		label, ok := driver.FindText(title)
		if !ok || math.Abs(float64(label.X-bounds.X)-32) > 1 {
			t.Errorf("tab %q label starts at %+v, want 10+16+6 pt past the left edge", title, label)
		}
		// Ink centers depend on the platform font; the tolerance is calibrated for macOS text.
		if runtime.GOOS != "darwin" {
			continue
		}
		x, y := int(bounds.X), int(bounds.Y)
		iconY := tabInkCenter(frame, image.Rect(x+10, y+3, x+26, y+25))
		labelY := tabInkCenter(frame, image.Rect(x+32, y+3, int(bounds.X+bounds.W)-24, y+25))
		if math.Abs(iconY-center) > 1 || math.Abs(labelY-center) > 0.5 {
			t.Errorf("tab %q pixel centers are icon=%.1f label=%.1f titlebar=%.1f", title, iconY, labelY, center)
		}
	}
}

func tabInkCenter(frame *image.RGBA, region image.Rectangle) float64 {
	first, last := -1, -1
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			if frame.RGBAAt(x, y).R >= 100 {
				if first == -1 {
					first = y
				}
				last = y
			}
		}
	}
	return float64(first+last+1) / 2
}
