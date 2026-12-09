package window

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
)

func TestTabBarOnlyShowsCurrentSessionAndConfirmsClosing(t *testing.T) {
	w := &Window{}
	w.state.Sessions = []model.Session{{ID: "one", ActiveTab: "a", Tabs: []model.Tab{
		{ID: "a", Name: "Alpha", Panes: []model.Pane{{ID: "p1", Status: model.Running}}},
		{ID: "b", Name: "Beta", Panes: []model.Pane{{ID: "p2", Status: model.Running}}},
	}}, {ID: "two", ActiveTab: "c", Tabs: []model.Tab{{ID: "c", Name: "Gamma"}}}}
	w.view.session, w.view.tab = "one", "a"
	w.loadCurrentTabs()
	d := ui.NewDriver(func(c *ui.Context) { w.tabbar(c) }, ui.DriverOptions{Width: 700, Height: 50, Accessibility: true})
	d.Settle()
	if _, ok := d.A11yFind(a11y.RoleTab, "Gamma"); ok {
		t.Fatal("other session's tab visible")
	}
	node, ok := d.A11yFind(a11y.RoleTab, "Beta")
	if !ok {
		t.Fatal("missing Beta")
	}
	point := geom.Pt(float32(node.Bounds.X+node.Bounds.W/2), float32(node.Bounds.Y+node.Bounds.H/2))
	d.Inject(input.Pointer{Kind: input.Press, Button: input.ButtonMiddle, Pos: point})
	d.Settle()
	if !w.closeTabsPrompt || !slices.Equal(w.closeTabIDs, []string{"b"}) {
		t.Fatalf("unexpected confirmation state: %+v", w.closeTabIDs)
	}
	w.showSession("two")
	w.closeTab("c")
	if !w.closeSession || w.closeID != "two" {
		t.Fatal("closing the last tab needs session-level confirmation")
	}
}

func TestTabAndTreeStatePersistsPerWindow(t *testing.T) {
	p := ipc.Profile{Root: filepath.Join(t.TempDir(), "profile")}
	m := NewManager(nil, p, nil)
	first := &Window{manager: m, slot: 0}
	first.view.session = "y"
	first.toggleSessionTree("x")
	first.persistSidebar()
	second := &Window{manager: m, slot: 1}
	second.view.session = "z"
	second.persistSidebar()
	state := readWindowSettings(p)
	if state.Workspaces[0].Active != "y" || state.Workspaces[1].Active != "z" {
		t.Fatalf("%+v", state.Workspaces)
	}
	if expanded, ok := state.Workspaces[0].Expanded["x"]; !ok || !expanded {
		t.Fatal("expansion not persisted")
	}
}
