package window

import (
	"path/filepath"
	"testing"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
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

func TestNewSessionMenu(t *testing.T) {
	w := &Window{state: model.State{Settings: model.Settings{Recents: []string{"/fixture/recent"}}}}
	items := w.createMenuItems()
	want := []string{"shell", "claude", "codex", "directory", "custom", "group", "recent:0"}
	if len(items) != len(want) {
		t.Fatalf("menu = %+v", items)
	}
	for i := range want {
		if items[i].Key != want[i] {
			t.Fatalf("item %d = %+v", i, items[i])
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
