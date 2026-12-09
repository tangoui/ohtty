package window

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
)

func TestNotificationBellOpensAnchoredPanel(t *testing.T) {
	w := &Window{}
	d := overlayTestDriver(w.page)
	d.Settle()
	click := func(name string) geom.Rect {
		t.Helper()
		b, ok := d.A11yFind(a11y.RoleButton, name)
		if !ok {
			t.Fatalf("missing button %q", name)
		}
		d.Click(geom.Pt(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2))
		d.Settle()
		return geom.R(b.Bounds.X, b.Bounds.Y, b.Bounds.W, b.Bounds.H)
	}
	checkClosed := func() {
		t.Helper()
		if _, ok := d.A11yFind(a11y.RoleDialog, i18n.Text("sidebar.notificationCenter")); ok || w.paletteOpen {
			t.Fatal("notification panel or command palette is still open")
		}
	}
	bell := i18n.Text("sidebar.notificationCenter")
	anchor := click(bell)
	panel, ok := d.A11yFind(a11y.RoleDialog, bell)
	if !ok || w.paletteOpen || panel.Bounds.Y < anchor.Bottom() || panel.Bounds.X > anchor.Right() ||
		(panel.Bounds.X+panel.Bounds.W) < anchor.X || panel.Bounds.W < 320 || panel.Bounds.W > 420 {
		t.Fatalf("expected a panel below the bell %v, got %v (found %t), command palette open = %t", anchor, panel, ok, w.paletteOpen)
	}
	if _, ok := d.A11yFind(a11y.RoleText, i18n.Text("attention.empty")); !ok {
		t.Fatal("missing empty state")
	}
	click(i18n.Text("sidebar.commandPalette"))
	checkClosed()
	click(bell)
	d.Key(input.KeyEscape, 0)
	checkClosed()
}

func TestBackgroundCodexCompletionUpdatesSidebar(t *testing.T) {
	background := model.Session{ID: "background", Name: "Background", Root: &model.Node{PaneID: "p"},
		Panes: []model.Pane{{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Codex}}}}
	for _, foreground := range []bool{true, false} {
		w := &Window{view: selection{session: "other"}, inputFocused: foreground}
		if got := w.sessionAppearance(background); got.tag != "processing" {
			t.Fatalf("before completion = %+v", got)
		}
		var alerts model.Attention
		alerts.Publish(model.AttentionEvent{SessionID: "background", PaneID: "p", Source: "codex", Reason: model.Done, At: time.Now()}, false)
		w.updateAttention(alerts)
		if got := w.sessionAppearance(background); got.tag != "success" || !got.attention {
			t.Fatalf("foreground %t: after completion = %+v", foreground, got)
		}
		if w.view.session != "other" || w.attentionBadge() != "1" {
			t.Fatalf("foreground %t: selection = %q, Dock badge = %q", foreground, w.view.session, w.attentionBadge())
		}
	}
}

func TestNotificationCenterIncludesUnrecordedScreenDetection(t *testing.T) {
	w := &Window{activities: map[string]activityState{"p": activityInferred}}
	w.state.Sessions = []model.Session{{ID: "s", Name: "Workspace", ActiveTab: "files",
		Tabs: []model.Tab{
			{ID: "files", Kind: model.FilesTab},
			{ID: "terminal", Name: "Codex", Kind: model.TerminalTab,
				Root: &model.Node{ID: "split", Direction: model.Across, Ratio: .5,
					First: &model.Node{PaneID: "q"}, Second: &model.Node{PaneID: "p"}},
				Panes: []model.Pane{
					{ID: "q", Status: model.Running, Command: model.Command{Kind: model.Shell}},
					{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Codex}},
				}},
		}}}
	d := overlayTestDriver(w.page)
	click := func(label string) {
		t.Helper()
		button, ok := d.A11yFind(a11y.RoleButton, label)
		if !ok {
			t.Fatalf("button %q missing", label)
		}
		d.Click(geom.Pt(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2))
	}
	d.Settle()
	click(i18n.Text("sidebar.attentionDescription", "count", 1))
	row, ok := d.A11yFind(a11y.RoleButton, "Workspace / Codex")
	if !ok || row.Description != i18n.Text("attention.screenInferred") {
		t.Fatalf("screen detection notification = %v", row)
	}
	click("Workspace / Codex")
	if w.view.session != "s" || w.view.tab != "terminal" || w.view.pane != "p" || w.notificationCenterOpen {
		t.Fatalf("screen notification opened %s/%s/%s, panel open = %t", w.view.session, w.view.tab, w.view.pane, w.notificationCenterOpen)
	}
	if _, ok := d.A11yFind(a11y.RoleButton, i18n.Text("sidebar.notificationCenter")); !ok {
		t.Fatal("opening the screen notification left it unread")
	}
}

func TestNotificationCenterOrdersAlertsByTime(t *testing.T) {
	for _, variant := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(variant.name, func(t *testing.T) {
			w := &Window{client: &client.Client{}}
			d := ui.NewDriver(w.page, ui.DriverOptions{Width: 900, Height: 600,
				Theme: workspaceTheme(variant.dark, nil), Accessibility: true})
			now := d.Now()
			for _, alert := range []struct {
				id, title, source string
				reason            model.Reason
				age               time.Duration
				exitCode          int
				read              bool
			}{
				{"done", "搜索改版", "codex", model.Done, 2 * time.Minute, 0, false},
				{"approval", "文档校对", "claude", model.Approval, 10 * time.Second, 0, false},
				{"failed", "构建", "shell", model.Failure, 12 * time.Minute, 2, true},
			} {
				w.state.Sessions = append(w.state.Sessions, model.Session{ID: alert.id, Name: alert.title})
				w.attention.Publish(model.AttentionEvent{SessionID: alert.id, PaneID: alert.id, Source: alert.source,
					Reason: alert.reason, At: now.Add(-alert.age), ExitCode: alert.exitCode}, alert.read)
			}
			d.Settle()
			bell, ok := d.A11yFind(a11y.RoleButton, i18n.Text("sidebar.attentionDescription", "count", 2))
			if !ok {
				t.Fatal("bell badge does not count both unread alerts")
			}
			d.Click(geom.Pt(bell.Bounds.X+bell.Bounds.W/2, bell.Bounds.Y+bell.Bounds.H/2))
			y := float32(0)
			for _, expected := range []struct{ title, reason string }{
				{"文档校对", model.Approval.Label()},
				{"搜索改版", model.Done.Label()},
				{"构建", i18n.Text("attention.commandFailed", "code", 2)},
			} {
				var row *a11y.Node
				for _, candidate := range d.A11yFindAll(a11y.RoleButton, expected.title) {
					if candidate.Description == expected.reason {
						row = candidate
						break
					}
				}
				if row == nil || row.Bounds.Y <= y {
					t.Fatalf("notification %q at %v is missing or out of order", expected.title, row)
				}
				y = row.Bounds.Y
			}
			if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
				if err := d.SavePNG(filepath.Join(evidence, "notification-center-"+variant.name+".png")); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
