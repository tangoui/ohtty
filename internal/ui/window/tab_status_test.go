package window

import (
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

// An agent's unread alert shows on its own tab row, not only on the
// session row, so a finished Codex beside a running Claude is visible.
func TestTabRowsNameUnreadAlerts(t *testing.T) {
	now := time.Now()
	s := model.Session{ID: "s", Name: "主目录", Dir: "/tmp", ActiveTab: "a", Tabs: []model.Tab{
		{ID: "a", Name: "claude · ~", Kind: model.TerminalTab, Root: &model.Node{PaneID: "c"},
			Panes: []model.Pane{{ID: "c", Name: "claude · ~", Status: model.Running, Command: model.Command{Kind: model.Claude}, LastActivity: now}}},
		{ID: "b", Name: "codex · ~", Kind: model.TerminalTab, Root: &model.Node{PaneID: "x"},
			Panes: []model.Pane{{ID: "x", Name: "codex · ~", Status: model.Running, Command: model.Command{Kind: model.Shell}, Foreground: "codex", LastActivity: now}}},
	}}
	w := &Window{state: model.State{Sessions: []model.Session{s}}, view: selection{session: "s", tab: "a", pane: "c"},
		expanded: map[string]bool{"s": true},
		attention: model.Attention{Latest: map[string]model.AttentionEvent{
			"x": {SessionID: "s", PaneID: "x", TabID: "b", Reason: model.Done, Source: "codex", Unread: true, At: now, Sequence: 1},
			"c": {SessionID: "s", PaneID: "c", TabID: "a", Reason: model.Answer, Source: "claude", Unread: true, At: now, Sequence: 2},
		}}}
	d := ui.NewDriver(w.sidebar, ui.DriverOptions{Width: 300, Height: 400, Accessibility: true})
	d.Settle()
	// The session row names the most urgent alert; the Codex row its own.
	done := paneAppearance(model.Pane{}, activityDone).label
	row, ok := d.A11yFind(a11y.RoleButton, "标签页 codex · ~")
	if !ok {
		t.Fatal("missing the Codex tab row")
	}
	tag, ok := d.FindText(done)
	if !ok || tag.Y < row.Bounds.Y || tag.Y+tag.H > row.Bounds.Y+row.Bounds.H {
		t.Fatalf("%q at %v, outside the Codex row %v", done, tag, row.Bounds)
	}
	if _, ok := d.FindText(paneAppearance(model.Pane{}, activityAnswer).label); !ok {
		t.Fatal("the Claude question is not named")
	}
	// Once read, the tab row goes back to the quiet check mark.
	event := w.attention.Latest["x"]
	event.Unread = false
	w.attention.Latest["x"] = event
	d.Settle()
	if _, ok := d.FindText(done); ok {
		t.Fatal("a read alert still shows its tag")
	}
}

// Unfolded tabs sit indented under their session's title, so they read as
// its children rather than as more sessions.
func TestTabRowsIndentUnderSession(t *testing.T) {
	s := model.Session{ID: "s", Name: "主目录", Dir: "/tmp", ActiveTab: "a", Tabs: []model.Tab{
		{ID: "a", Name: "gemini", Kind: model.TerminalTab, Root: &model.Node{PaneID: "c"},
			Panes: []model.Pane{{ID: "c", Name: "gemini", Status: model.Running, Command: model.Command{Kind: model.Shell}}}},
		{ID: "b", Name: "claude", Kind: model.TerminalTab, Root: &model.Node{PaneID: "x"},
			Panes: []model.Pane{{ID: "x", Name: "claude", Status: model.Running, Command: model.Command{Kind: model.Claude}}}},
	}}
	w := &Window{state: model.State{Sessions: []model.Session{s}}, view: selection{session: "s", tab: "a", pane: "c"},
		expanded: map[string]bool{"s": true}}
	d := ui.NewDriver(w.sidebar, ui.DriverOptions{Width: 300, Height: 400, Accessibility: true})
	d.Settle()
	session, ok := d.A11yFind(a11y.RoleButton, "主目录")
	if !ok {
		t.Fatal("missing the session row")
	}
	tab, ok := d.A11yFind(a11y.RoleButton, "标签页 claude")
	if !ok {
		t.Fatal("missing the tab row")
	}
	if indent := tab.Bounds.X - session.Bounds.X; indent < sidebarTreeIndent {
		t.Fatalf("tab row indented %v px under its session, want at least %d", indent, sidebarTreeIndent)
	}
}
