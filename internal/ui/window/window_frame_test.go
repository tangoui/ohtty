package window

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
)

// framedWindow is a headless window with a frame, standing in for a uihost
// window: frameless by default, or with macOS' system buttons.
type framedWindow struct {
	w, h  float32
	info  ui.WindowFrameInfo
	moves int
	tree  *a11y.Tree
}

func (f *framedWindow) Size() geom.Size                                   { return geom.Size{W: f.w, H: f.h} }
func (f *framedWindow) Scale() float32                                    { return 1 }
func (f *framedWindow) Invalidate()                                       {}
func (f *framedWindow) InvalidateAt(time.Time)                            {}
func (f *framedWindow) SetCursor(input.Cursor)                            {}
func (f *framedWindow) ReadClipboard() string                             { return "" }
func (f *framedWindow) WriteClipboard(string)                             {}
func (f *framedWindow) SetTextInput(bool, geom.Rect)                      {}
func (f *framedWindow) Present(*image.RGBA) error                         { return nil }
func (f *framedWindow) FrameInfo() ui.WindowFrameInfo                     { return f.info }
func (f *framedWindow) SetWindowState(s ui.WindowState)                   { f.info.State = s }
func (f *framedWindow) CloseWindow()                                      {}
func (f *framedWindow) StartWindowMove()                                  { f.moves++ }
func (f *framedWindow) AccessibilityEnabled() bool                        { return true }
func (f *framedWindow) AccessibilityUpdate(t *a11y.Tree, _ []a11y.NodeID) { f.tree = t }

// button returns the bounds of the button named one of names.
func (f *framedWindow) button(names ...string) (a11y.Rect, bool) {
	var found *a11y.Node
	f.tree.Walk(func(n *a11y.Node, _ int) bool {
		if found == nil && n.Role == a11y.RoleButton && slices.Contains(names, n.Name) {
			found = n
		}
		return found == nil
	})
	if found == nil {
		return a11y.Rect{}, false
	}
	return found.Bounds, true
}

// node returns the bounds of the node with role and name.
func (f *framedWindow) node(role a11y.Role, name string) (a11y.Rect, bool) {
	var found *a11y.Node
	f.tree.Walk(func(n *a11y.Node, _ int) bool {
		if found == nil && n.Role == role && n.Name == name {
			found = n
		}
		return found == nil
	})
	if found == nil {
		return a11y.Rect{}, false
	}
	return found.Bounds, true
}

func runFramed(t *testing.T, f *framedWindow, page func(*ui.Context)) *ui.Runner {
	t.Helper()
	r := ui.NewRunner(page, ui.RunnerOptions{})
	r.Attach(f)
	for range 2 {
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func press(t *testing.T, r *ui.Runner, p geom.Point) {
	t.Helper()
	r.HandleEvent(input.Pointer{Kind: input.Move, Pos: p})
	r.HandleEvent(input.Pointer{Kind: input.Press, Pos: p})
	r.HandleEvent(input.Pointer{Kind: input.Release, Pos: p})
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
}

// On a frameless window the title rows end with the window buttons in the
// window's corner, and their empty parts move the window.
func TestTitleRowsOfFramelessWindow(t *testing.T) {
	closeNames := []string{ui.ZhCN.Close, ui.EnUS.Close}
	session := model.Session{ID: "s", Name: "S", ActiveTab: "a", Tabs: []model.Tab{{ID: "a", Kind: model.TerminalTab, Name: "one"}}}
	tabbar := func() *Window {
		w := &Window{state: model.State{Sessions: []model.Session{session}}}
		w.view.session, w.view.tab = session.ID, "a"
		w.loadCurrentTabs()
		return w
	}
	settings := func() *Window { return &Window{settingsSection: alertsSection} }
	for _, tc := range []struct {
		name  string
		page  func(*Window) func(*ui.Context)
		w     float32
		empty geom.Point // a point in the row's empty part
	}{
		{"tab bar", func(w *Window) func(*ui.Context) { return func(c *ui.Context) { w.tabbar(c) } }, 900, geom.Pt(500, 19)},
		{"settings", func(w *Window) func(*ui.Context) { return w.settingsWorkspace }, 900, geom.Pt(600, 19)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := tabbar()
			if tc.name == "settings" {
				w = settings()
			}
			f := &framedWindow{w: tc.w, h: 300}
			r := runFramed(t, f, tc.page(w))
			closeButton, ok := f.button(closeNames...)
			// On macOS Tango draws traffic lights inset from the corner;
			// elsewhere the buttons fill the window's top right corner.
			if !ok || !systemTrafficLights() && (closeButton.X+closeButton.W != tc.w || closeButton.Y != 0) {
				t.Fatalf("close button %+v, %v", closeButton, ok)
			}
			for _, names := range [][]string{{ui.ZhCN.TitleBar.Minimize, ui.EnUS.TitleBar.Minimize}, {ui.ZhCN.TitleBar.Maximize, ui.EnUS.TitleBar.Maximize}} {
				if systemTrafficLights() {
					break
				}
				if b, ok := f.button(names...); !ok || b.X >= closeButton.X {
					t.Fatalf("%v: %+v, %v", names, b, ok)
				}
			}
			press(t, r, tc.empty)
			if f.moves != 1 {
				t.Fatalf("pressing the empty title row moved the window %d times", f.moves)
			}

			// macOS draws its own buttons: the row draws none.
			mac := &framedWindow{w: tc.w, h: 300, info: ui.WindowFrameInfo{SystemButtons: true}}
			runFramed(t, mac, tc.page(w))
			if b, ok := mac.button(closeNames...); ok {
				t.Fatalf("drew a close button over the system's: %+v", b)
			}
		})
	}
}

// The sidebar's header shows the app's brand on a frameless window, where
// macOS has its traffic lights, and moves the window from it.
func TestSidebarHeaderMovesFramelessWindow(t *testing.T) {
	w := &Window{}
	f := &framedWindow{w: 300, h: 200}
	r := runFramed(t, f, w.sidebarHeader)
	logo, ok := f.node(a11y.RoleImage, "ohtty")
	// Centered in the title row, which macOS shortens to its traffic lights.
	if middle := (workspaceTitleHeight - titleControlBottomInset()) / 2; !ok || logo.X < ui.ResizeBorder || logo.X+logo.W > 120 || logo.Y+logo.H/2 != middle {
		t.Fatalf("app icon %+v, %v", logo, ok)
	}
	press(t, r, geom.Pt(logo.X+logo.W/2, logo.Y+logo.H/2))
	if f.moves != 1 {
		t.Fatalf("pressing the app icon moved the window %d times", f.moves)
	}
	press(t, r, geom.Pt(150, 19))
	if f.moves != 2 {
		t.Fatalf("moves = %d", f.moves)
	}

	mac := &framedWindow{w: 300, h: 200, info: ui.WindowFrameInfo{SystemButtons: true}}
	runFramed(t, mac, w.sidebarHeader)
	if b, ok := mac.node(a11y.RoleImage, "ohtty"); ok {
		t.Fatalf("app icon under the traffic lights: %+v", b)
	}
}

// The collapsed sidebar keeps the app's icon, centered and level with the
// tab bar, and moves the window from it.
func TestCollapsedSidebarShowsAppIcon(t *testing.T) {
	w := &Window{sidebarCollapsed: true}
	f := &framedWindow{w: 44, h: 300}
	r := runFramed(t, f, w.compactSidebar)
	logo, ok := f.node(a11y.RoleImage, "ohtty")
	if !ok || logo.X+logo.W/2 != 22 || logo.Y+logo.H/2 != 19 {
		t.Fatalf("app icon %+v, %v", logo, ok)
	}
	press(t, r, geom.Pt(22, 19))
	if f.moves != 1 {
		t.Fatalf("pressing the app icon moved the window %d times", f.moves)
	}
	mac := &framedWindow{w: 44, h: 300, info: ui.WindowFrameInfo{SystemButtons: true}}
	runFramed(t, mac, w.compactSidebar)
	if b, ok := mac.node(a11y.RoleImage, "ohtty"); ok {
		t.Fatalf("app icon in the collapsed sidebar on macOS: %+v", b)
	}
}
