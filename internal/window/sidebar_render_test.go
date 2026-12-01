package window

import (
	"fmt"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
)

func TestSidebarListCardsAndMixedPresentation(t *testing.T) {
	now := time.Now()
	w := Window{
		view:     selection{session: "build", tab: "git"},
		expanded: map[string]bool{"build": true},
		branches: map[string]string{"build": "main"},
		attention: model.Attention{Latest: map[string]model.AttentionEvent{"agent": {
			Reason: model.Answer, Unread: true, Summary: "确认候选窗位置\n下方细节", At: now,
		}}},
		state: model.State{Sessions: []model.Session{
			{ID: "review", Name: "审核", Dir: t.TempDir(), Panes: []model.Pane{{ID: "agent"}}},
			{ID: "build", Name: "构建", Dir: t.TempDir(), Tabs: []model.Tab{
				{ID: "term", Name: "Shell", Panes: []model.Pane{{ID: "term", LastActivity: now}}},
				{ID: "git", Kind: model.GitTab, Name: "Git"},
			}},
		}},
	}
	d := ui.NewDriver(w.sidebar, ui.DriverOptions{Width: 300, Height: 490, Accessibility: true})
	check := func(cards, mixed bool, buildHeight, reviewHeight float32) {
		t.Helper()
		d.Settle()
		for _, expected := range []struct {
			name     string
			height   float32
			selected bool
		}{{"构建", buildHeight, true}, {"审核", reviewHeight, false}} {
			found, ok := d.A11yFind(a11y.RoleButton, expected.name)
			if !ok || found.Bounds.H != expected.height || found.States.Has(a11y.Selected) != expected.selected {
				t.Fatalf("%s row = %+v, want height %v, selected %v", expected.name, found, expected.height, expected.selected)
			}
		}
		for _, expected := range []struct {
			label   string
			visible bool
		}{{"确认候选窗位置", mixed || cards}, {"⎇ main · 刚刚", cards}, {"下方细节", false}} {
			if _, visible := d.FindText(expected.label); visible != expected.visible {
				t.Fatalf("visibility of %q = %t, want %t", expected.label, visible, expected.visible)
			}
		}
		tab, ok := d.A11yFind(a11y.RoleButton, "标签页 Git")
		if !ok || !tab.States.Has(a11y.Selected) {
			t.Fatalf("selected Git tab = %+v", tab)
		}
	}
	check(false, true, 30, 44)
	w.setSidebarAttentionCards(false)
	check(false, false, 30, 30)
	w.setSidebarMode(sidebarCards)
	check(true, false, 44, 44)
	w.setSidebarDensity(true)
	check(true, false, 34, 34)
	w.setSidebarMode(sidebarList)
	check(false, false, 24, 24)
}

func TestSidebarSwitchKeepsFirstVisibleSession(t *testing.T) {
	var w Window
	for i := range 28 {
		id := fmt.Sprintf("会话 %02d", i)
		w.state.Sessions = append(w.state.Sessions, model.Session{ID: id, Name: id})
	}
	w.view.session = "会话 10"
	d := ui.NewDriver(w.sidebar, ui.DriverOptions{Width: 300, Height: 360, Accessibility: true})
	d.Settle()
	d.Scroll(geom.Pt(120, 130), 258)
	d.Settle()
	top := w.sidebarTop
	if top.id == "" || top.id == "会话 00" {
		t.Fatalf("viewport did not move: %+v", top)
	}
	w.setSidebarMode(sidebarCards)
	d.Settle()
	if w.sidebarTop.id != top.id || w.view.session != "会话 10" {
		t.Fatalf("mode switch moved viewport from %+v to %+v or changed the selection to %q", top, w.sidebarTop, w.view.session)
	}
}
