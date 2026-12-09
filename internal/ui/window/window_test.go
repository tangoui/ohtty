package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
)

func TestReconcileSelectionAndMaximize(t *testing.T) {
	first := model.Session{ID: "first", Root: &model.Node{ID: "branch", Direction: model.Across, Ratio: .5, First: &model.Node{PaneID: "a"}, Second: &model.Node{PaneID: "b"}}}
	second := model.Session{ID: "second", Root: &model.Node{PaneID: "c"}}
	v := selection{}
	v.update([]model.Session{first, second})
	if v.session != "first" || v.pane != "a" {
		t.Fatalf("initial selection: %+v", v)
	}
	v.move(&first, 1)
	v.toggleMax()
	if v.pane != "b" || v.maximized != "b" || first.Root.Second.PaneID != "b" {
		t.Fatalf("maximize: %+v / %+v", v, first.Root)
	}
	v.toggleMax()
	if v.maximized != "" {
		t.Fatalf("restore: %+v", v)
	}
	v.selectSession("second")
	v.update([]model.Session{first, second})
	if v.pane != "c" {
		t.Fatalf("switch: %+v", v)
	}
	v.update(nil)
	if v.pane != "" || v.session != "" {
		t.Fatalf("empty: %+v", v)
	}
}

func TestWorkspaceDividerDrag(t *testing.T) {
	w := &Window{view: selection{session: "session", pane: "a"}, terms: make(map[string]*paneView)}
	w.state.Sessions = []model.Session{{ID: "session", Name: "Work", Dir: "/work", Root: &model.Node{
		ID: "branch", Direction: model.Across, Ratio: .5, First: &model.Node{PaneID: "a"}, Second: &model.Node{PaneID: "b"},
	}, Panes: []model.Pane{{ID: "a", LastCommand: "shell a"}, {ID: "b", LastCommand: "shell b"}}}}
	driver := ui.NewDriver(w.page, ui.DriverOptions{Width: 1140, Height: 720, Accessibility: true})
	driver.Settle()
	bars := driver.A11yFindAll(a11y.RoleSeparator, "")
	if len(bars) != 2 {
		t.Fatalf("expected sidebar and workspace dividers, got %d", len(bars))
	}
	bar := bars[1]
	from := geom.Pt(float32(bar.Bounds.X+bar.Bounds.W/2), float32(bar.Bounds.Y+bar.Bounds.H/2))
	driver.Drag(from, geom.Pt(from.X+100, from.Y))
	bars = driver.A11yFindAll(a11y.RoleSeparator, "")
	if len(bars) != 2 || bars[1].ValueNow < 60 {
		t.Fatalf("divider did not follow a pointer drag: %+v", bar)
	}
}
