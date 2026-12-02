package window

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
)

func TestDefaultDirectoryPriority(t *testing.T) {
	home := t.TempDir()
	defaults := filepath.Join(home, "default")
	session := filepath.Join(home, "session")
	current := filepath.Join(home, "current")
	w := &Window{home: home}
	if got := w.defaultDirectory(); got != home {
		t.Fatal(got)
	}
	w.state.Settings.DefaultDir = defaults
	if got := w.defaultDirectory(); got != defaults {
		t.Fatal(got)
	}
	w.state.Sessions = []model.Session{{ID: "s", Dir: session, Panes: []model.Pane{{ID: "p"}}}}
	w.view = selection{session: "s", pane: "p"}
	if got := w.defaultDirectory(); got != session {
		t.Fatal(got)
	}
	w.state.Sessions[0].Panes[0].CurrentDir = current
	if got := w.defaultDirectory(); got != current {
		t.Fatal(got)
	}
	w.state.Sessions[0].Panes[0].CurrentDirRemote = true
	if got := w.defaultDirectory(); got != session {
		t.Fatalf("remote OSC directory = %q", got)
	}
}

func TestSidebarCreateMenu(t *testing.T) {
	w := &Window{home: "/fixture", client: &client.Client{}}
	w.client.Welcome.Capabilities = ipc.TerminalSSHV1
	checkSeparators := func() {
		t.Helper()
		items := w.sidebarMenuItems()
		for i, item := range items {
			if item.Divider && (i == 0 || i == len(items)-1 || items[i-1].Divider) {
				t.Fatalf("stray separator at index %d: %+v", i, items)
			}
		}
	}
	checkSeparators()
	w.state.Settings.Recents = []string{"/fixture", "/fixture/recent"}
	checkSeparators()

	for _, dark := range []bool{false, true} {
		d := ui.NewDriver(w.sidebarHeader, ui.DriverOptions{
			Width: 400, Height: 430, Scale: 2, Accessibility: true,
			Theme: configuredWorkspaceTheme(dark, terminalAppearance{}),
		})
		d.Settle()
		if err := d.ClickLabel("侧栏更多操作"); err != nil {
			t.Fatal(err)
		}
		for _, label := range []string{"命令面板", "新建 Claude", "新建 Codex"} {
			if _, ok := d.A11yFind(a11y.RoleMenuItem, label); ok {
				t.Errorf("unexpected creation menu item %q", label)
			}
		}
		shell, ok := d.A11yFind(a11y.RoleMenuItem, "新建 Shell")
		if !ok {
			t.Fatal("missing Shell action")
		}
		d.Move(geom.Pt(shell.Bounds.X+shell.Bounds.W/2, shell.Bounds.Y+shell.Bounds.H/2))
		d.Settle()
		recent, ok := d.A11yFind(a11y.RoleGroup, "最近目录")
		if !ok {
			t.Fatal("missing recent directory group")
		}
		for _, label := range []string{"~", filepath.Join("~", "recent")} {
			if item, ok := d.A11yFind(a11y.RoleMenuItem, label); !ok || item.Parent != recent.ID {
				t.Errorf("%q does not belong to the recent directory group: %+v", label, item)
			}
		}
		if evidence := os.Getenv("OHTTY_T49_EVIDENCE"); evidence != "" {
			appearance := "light"
			if dark {
				appearance = "dark"
			}
			if err := d.SavePNG(filepath.Join(evidence, fmt.Sprintf("%s-menu@2x.png", appearance))); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestSidebarCollapsePreservesWidth(t *testing.T) {
	profile := ipc.Profile{Root: filepath.Join(t.TempDir(), "profile")}
	manager := NewManager(nil, profile, nil)
	w := &Window{manager: manager, sidebarWidth: 325}
	w.toggleGroup("host:local")
	w.toggleGroup("attention")
	w.toggleSidebar()
	restored := readWindowSettings(profile)
	if restored.SidebarWidth != 325 || !restored.SidebarCollapsed || !restored.CollapsedGroups["attention"] || !restored.CollapsedGroups["host:local"] {
		t.Fatalf("%+v", restored)
	}
}
