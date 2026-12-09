package window

import (
	"fmt"
	"image"
	"image/draw"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
)

func overflowingTabBar(t *testing.T) (*Window, *ui.Driver) {
	t.Helper()
	session := model.Session{ID: "session", Name: "Workspace", ActiveTab: "tab-01"}
	for i := 1; i <= 12; i++ {
		name := fmt.Sprintf("tab-%02d", i)
		session.Tabs = append(session.Tabs, model.Tab{ID: name, Name: name})
	}
	w := &Window{state: model.State{Sessions: []model.Session{session}}}
	w.showSession(session.ID)
	th := workspaceTheme(false, nil)
	tuneWindowTheme(th)
	d := ui.NewDriver(func(c *ui.Context) { w.tabbar(c) }, ui.DriverOptions{
		Width: 650, Height: 430, Theme: th, Accessibility: true,
	})
	d.Settle()
	return w, d
}

func TestTabBarWheelScrollsBothAxes(t *testing.T) {
	w, d := overflowingTabBar(t)
	firstVisible := func() a11y.Node {
		d.Settle()
		view, ok := d.A11yFind(a11y.RoleTabList, "会话标签")
		if !ok {
			t.Fatal("tab list not found")
		}
		for i := 1; i <= 12; i++ {
			tab, ok := d.A11yFind(a11y.RoleTab, fmt.Sprintf("tab-%02d", i))
			if !ok || tab.Bounds.X+tab.Bounds.W <= view.Bounds.X+tabLeadingGutter {
				continue
			}
			if tab.Bounds.X != view.Bounds.X+tabLeadingGutter {
				t.Fatalf("leading tab %q starts at %v in %v", tab.Name, tab.Bounds, view.Bounds)
			}
			return *tab
		}
		t.Fatal("no visible tab")
		return a11y.Node{}
	}
	start := firstVisible()
	at := geom.Pt(start.Bounds.X+10, start.Bounds.Y+10)
	d.Inject(input.Scroll{Pos: at, DX: 33, DY: 2})
	if tab := firstVisible(); tab.Name != "tab-02" {
		t.Fatalf("horizontal gesture led with %q, want tab-02", tab.Name)
	}
	d.Scroll(at, 35)
	if tab := firstVisible(); tab.Name != "tab-03" {
		t.Fatalf("vertical wheel led with %q, want tab-03", tab.Name)
	}
	d.Scroll(at, -35)
	if tab := firstVisible(); tab.Name != "tab-02" {
		t.Fatalf("reverse wheel led with %q, want tab-02", tab.Name)
	}
	if w.tabs.active != "tab-01" {
		t.Fatal("scrolling changed the active tab")
	}
}

func TestTabBarThumbSitsBelowLabelsAndCanBeDragged(t *testing.T) {
	w, d := overflowingTabBar(t)
	w.selectTab("tab-12")
	d.Settle()
	active, ok := d.A11yFind(a11y.RoleTab, "tab-12")
	if !ok || active.States.Has(a11y.Offscreen) {
		t.Fatal("last tab did not scroll into view")
	}
	viewport, ok := d.A11yFind(a11y.RoleTabList, "会话标签")
	if !ok {
		t.Fatal("missing tab list")
	}
	d.Move(geom.Pt(active.Bounds.X+10, active.Bounds.Y+10))
	frame := d.Settle()
	hovered := image.NewRGBA(frame.Bounds())
	draw.Draw(hovered, hovered.Bounds(), frame, image.Point{}, draw.Src)
	d.Move(geom.Pt(10, 100))
	rest := d.Settle()
	thumb := tabBarPaintChange(rest, hovered, image.Rect(int(viewport.Bounds.X), int(active.Bounds.Y+20), int(viewport.Bounds.X+viewport.Bounds.W), workspaceTitleHeight))
	if thumb.Empty() || thumb.Dy() > 4 || thumb.Min.Y < int(active.Bounds.Y+active.Bounds.H) {
		t.Fatalf("hover thumb %v overlaps the pill %v or exceeds 4 pt", thumb, active.Bounds)
	}
	grab := geom.Pt(float32((thumb.Min.X+thumb.Max.X)/2), float32((thumb.Min.Y+thumb.Max.Y)/2))
	d.Move(grab)
	d.Drag(grab, geom.Pt(grab.X-50, grab.Y))
	first, ok := d.A11yFind(a11y.RoleTab, "tab-12")
	if ok && first.Bounds.X <= active.Bounds.X {
		t.Fatalf("drag did not move the last tab rightwards: %v → %v", active.Bounds.X, first.Bounds.X)
	}
}

func TestTabRenameInputStaysInsideItsPill(t *testing.T) {
	w, d := overflowingTabBar(t)
	w.selectTab("tab-12")
	d.Settle()
	w.renameTabID, w.renameTabName, w.renameTabFocus = "tab-12", "新的终端名称", true
	d.Settle()
	frame := d.Settle()
	tab, ok := d.A11yFind(a11y.RoleTab, "tab-12")
	field, hasField := d.A11yFind(a11y.RoleTextbox, "标签页名称")
	if !ok || !hasField {
		t.Fatal("missing tab or inline editor")
	}
	if field.Bounds.Y < tab.Bounds.Y || field.Bounds.Y+field.Bounds.H > tab.Bounds.Y+tab.Bounds.H ||
		field.Bounds.Y+field.Bounds.H/2 != tab.Bounds.Y+tab.Bounds.H/2 {
		t.Fatalf("editor %v differs in height or center from tab %v", field.Bounds, tab.Bounds)
	}
	viewport, ok := d.A11yFind(a11y.RoleTabList, "会话标签")
	if !ok || tab.Bounds.X+tab.Bounds.W > viewport.Bounds.X+viewport.Bounds.W || tab.Bounds.H != tabPillHeight {
		t.Fatalf("edited tab %v is clipped by %v", tab.Bounds, viewport.Bounds)
	}
	pixelX := int(tab.Bounds.X + tab.Bounds.W/2)
	top, bottom := int(tab.Bounds.Y), int(tab.Bounds.Y+tab.Bounds.H)-1
	if frame.RGBAAt(pixelX, top) == frame.RGBAAt(pixelX, top-1) ||
		frame.RGBAAt(pixelX, bottom) == frame.RGBAAt(pixelX, bottom+1) {
		t.Fatal("input frame does not span the full tab height")
	}
	if _, ok := d.A11yFind(a11y.RoleButton, "关闭标签 tab-12"); ok {
		t.Fatal("close button is still visible while editing")
	}
	d.Key(input.KeyEscape, 0)
	if w.renameTabID != "" {
		t.Fatal("Escape did not cancel rename")
	}
}

func tabBarPaintChange(before, after *image.RGBA, region image.Rectangle) image.Rectangle {
	var changed image.Rectangle
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
				changed = changed.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return changed
}
