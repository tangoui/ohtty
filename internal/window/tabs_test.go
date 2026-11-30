package window

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
)

func TestSessionTabsCloseAndReorder(t *testing.T) {
	var tabs sessionTabs
	for _, id := range []string{"a", "b", "c"} {
		tabs.open(id)
	}
	tabs.open("b")
	tabs.move("c", "a")
	if !slices.Equal(tabs.ids, []string{"c", "a", "b"}) || tabs.active != "b" {
		t.Fatalf("%+v", tabs)
	}
	tabs.close("b")
	if tabs.active != "a" {
		t.Fatalf("did not select the left tab: %+v", tabs)
	}
	tabs.close("c")
	tabs.close("a")
	tabs.reconcile([]model.Session{{ID: "a"}})
	if len(tabs.ids) != 0 || tabs.active != "" {
		t.Fatalf("closed tab reopened: %+v", tabs)
	}
}

func TestTabBarDragAndMiddleClick(t *testing.T) {
	w := &Window{}
	w.state.Sessions = []model.Session{{ID: "a", Name: "Alpha"}, {ID: "b", Name: "Beta"}, {ID: "c", Name: "Gamma"}}
	for _, id := range []string{"a", "b", "c"} {
		w.tabs.open(id)
	}
	d := ui.NewDriver(w.tabbar, ui.DriverOptions{Width: 700, Height: 50, Accessibility: true})
	d.Settle()
	point := func(label string) geom.Point {
		node, ok := d.A11yFind(a11y.RoleTab, label)
		if !ok {
			t.Fatalf("missing tab %s", label)
		}
		return geom.Pt(float32(node.Bounds.X+node.Bounds.W/2)-8, float32(node.Bounds.Y+node.Bounds.H/2))
	}
	d.Drag(point("Gamma"), point("Alpha"))
	if !slices.Equal(w.tabs.ids, []string{"c", "a", "b"}) {
		t.Fatalf("drag order = %v", w.tabs.ids)
	}
	d.Inject(input.Pointer{Kind: input.Press, Button: input.ButtonMiddle, Pos: point("Beta")})
	d.Settle()
	if !slices.Equal(w.tabs.ids, []string{"c", "a"}) || len(w.state.Sessions) != 3 {
		t.Fatalf("middle click affected sessions: %+v", w.tabs)
	}
}

func TestTabAndTreeStatePersistsPerWindow(t *testing.T) {
	p := ipc.Profile{Root: filepath.Join(t.TempDir(), "profile")}
	m := NewManager(nil, p, nil)
	first := &Window{manager: m, slot: 0}
	first.tabs.open("x")
	first.tabs.open("y")
	first.toggleSessionTree("x")
	first.persistSidebar()
	second := &Window{manager: m, slot: 1}
	second.tabs.open("z")
	second.persistSidebar()
	state := readWindowSettings(p)
	if !slices.Equal(state.Workspaces[0].Tabs, []string{"x", "y"}) || state.Workspaces[0].Active != "y" || !slices.Equal(state.Workspaces[1].Tabs, []string{"z"}) {
		t.Fatalf("%+v", state.Workspaces)
	}
	if expanded, ok := state.Workspaces[0].Expanded["x"]; !ok || !expanded {
		t.Fatal("expansion not persisted")
	}
}
