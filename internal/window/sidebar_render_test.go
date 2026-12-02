package window

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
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
			{ID: "build", Name: "构建", Dir: "workspace", Tabs: []model.Tab{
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
		}{{"确认候选窗位置", false}, {"刚刚", true}, {"下方细节", false}} {
			if _, visible := d.FindText(expected.label); visible != expected.visible {
				t.Fatalf("visibility of %q = %t, want %t", expected.label, visible, expected.visible)
			}
		}
		tab, ok := d.A11yFind(a11y.RoleButton, "标签页 Git")
		if !ok || !tab.States.Has(a11y.Selected) {
			t.Fatalf("selected Git tab = %+v", tab)
		}
	}
	check(false, true, 32, 32)
	w.setSidebarAttentionCards(false)
	check(false, false, 32, 32)
	w.setSidebarMode(sidebarCards)
	check(true, false, 32, 32)
	w.setSidebarDensity(true)
	check(true, false, 32, 32)
	w.setSidebarMode(sidebarList)
	check(false, false, 32, 32)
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

func TestMixedSplitSidebarPanesAlign(t *testing.T) {
	for _, agentIndex := range []int{0, 1} {
		t.Run(fmt.Sprintf("agent-at-%d", agentIndex), func(t *testing.T) {
			panes := []model.Pane{
				{ID: "a", Name: "zsh · ~ 1", Command: model.Command{Kind: model.Shell}},
				{ID: "b", Name: "zsh · ~ 2", Command: model.Command{Kind: model.Shell}},
				{ID: "c", Name: "zsh · ~ 3", Command: model.Command{Kind: model.Shell}},
				{ID: "d", Name: "zsh · 工作区", Command: model.Command{Kind: model.Shell}},
			}
			panes[agentIndex].Name = "claude · ~"
			panes[agentIndex].Command.Kind = model.Claude
			root := &model.Node{ID: "split", Direction: model.Across, Ratio: .5,
				First: &model.Node{ID: "left", Direction: model.Down, Ratio: .5,
					First: &model.Node{PaneID: "a"}, Second: &model.Node{PaneID: "b"}},
				Second: &model.Node{ID: "right", Direction: model.Down, Ratio: .5,
					First: &model.Node{PaneID: "c"}, Second: &model.Node{PaneID: "d"}},
			}
			session := model.Session{ID: "work", Name: "多分屏示例", ActiveTab: "term", Tabs: []model.Tab{
				{ID: "term", Name: "分屏终端", Kind: model.TerminalTab, Panes: panes, Root: root},
				{ID: "git", Name: "Git · 变更", Kind: model.GitTab},
				{ID: "files", Name: "文件 · src", Kind: model.FilesTab},
			}}
			w := &Window{
				state:    model.State{Sessions: []model.Session{session}},
				view:     selection{session: session.ID, tab: "term", pane: panes[0].ID},
				expanded: map[string]bool{session.ID: true},
			}

			for _, dark := range []bool{false, true} {
				for _, prefs := range []sidebarPreferences{{Mode: sidebarList, Compact: true}, {Mode: sidebarCards}} {
					w.sidebarPrefs = prefs
					d := ui.NewDriver(w.sidebar, ui.DriverOptions{Width: 330, Height: 400, Scale: 2, Accessibility: true,
						Theme: configuredWorkspaceTheme(dark, terminalAppearance{})})
					d.Settle()
					tab, ok := d.A11yFind(a11y.RoleButton, "标签页 分屏终端")
					if !ok {
						t.Fatal("missing split tab")
					}
					var previous *a11y.Node
					var left float32
					for i, pane := range panes {
						prefix := "分屏 "
						if i == agentIndex {
							prefix = "标签页 "
						}
						row, ok := d.A11yFind(a11y.RoleButton, prefix+pane.Name)
						if !ok {
							t.Fatalf("missing pane %q", pane.Name)
						}
						label, ok := d.FindText(pane.Name)
						if !ok || row.Bounds.X <= tab.Bounds.X {
							t.Fatalf("pane %q outside its branch: row %+v, label %+v", pane.Name, row.Bounds, label)
						}
						if previous != nil && (row.Parent != previous.Parent || row.Bounds.X != previous.Bounds.X ||
							row.Bounds.W != previous.Bounds.W || row.Bounds.Y != previous.Bounds.Y+previous.Bounds.H || label.X != left) {
							t.Fatalf("pane %q at %+v (label x=%v) does not align with %q at %+v (label x=%v)",
								pane.Name, row.Bounds, label.X, previous.Name, previous.Bounds, left)
						}
						centerDelta := label.Center().Y - (row.Bounds.Y + row.Bounds.H/2)
						if row.Bounds.H != 28 || label.H >= row.Bounds.H || math.Abs(float64(centerDelta)) > 0.5 {
							t.Errorf("%q text must have its natural line height and be centered: row=%+v label=%+v", pane.Name, row.Bounds, label)
						}
						previous, left = row, label.X
					}
					for _, name := range []string{"分屏终端", "Git · 变更", "文件 · src"} {
						row, ok := d.A11yFind(a11y.RoleButton, "标签页 "+name)
						label, labelOK := d.FindText(name)
						if !ok || !labelOK || row.Bounds.H != 28 || label.H >= row.Bounds.H ||
							math.Abs(float64(label.Center().Y-(row.Bounds.Y+row.Bounds.H/2))) > 0.5 {
							t.Errorf("tab %q has misaligned text: row=%+v label=%+v", name, row, label)
						}
					}
					evidence := os.Getenv("OHTTY_T49_EVIDENCE")
					if evidence != "" {
						appearance := "light"
						if dark {
							appearance = "dark"
						}
						hover, _ := d.A11yFind(a11y.RoleButton, "分屏 "+panes[2].Name)
						d.Move(geom.Pt(hover.Bounds.X+hover.Bounds.W/2, hover.Bounds.Y+hover.Bounds.H/2))
						filename := fmt.Sprintf("%s-%s-agent-at-%d@2x.png", appearance, prefs.Mode, agentIndex)
						if err := d.SavePNG(filepath.Join(evidence, filename)); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
		})
	}
}
