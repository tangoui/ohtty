package model

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestTabKindsPreserveLegacyTerminalAndPermitInspectionOnlySession(t *testing.T) {
	dir := t.TempDir()
	state := NewState()
	state.Sessions = []Session{{ID: "session", Name: "Name", HostID: "local", Dir: dir,
		Tabs: []Tab{{ID: "terminal", Root: &Node{PaneID: "pane"},
			Panes: []Pane{{ID: "pane", Status: Running, Command: Command{Kind: Shell}}}}},
		ActiveTab: "terminal"}}
	s := &state.Sessions[0]
	if !s.MigrateTabs() || s.Tabs[0].Kind != TerminalTab {
		t.Fatalf("legacy terminal did not migrate: %+v", s.Tabs)
	}
	s.Tabs = append(s.Tabs, Tab{ID: "files", Kind: FilesTab, Directory: dir}, Tab{ID: "git", Kind: GitTab, Directory: dir})
	if err := s.MoveTab("files", "terminal"); err != nil {
		t.Fatal(err)
	}
	if s.Root == nil || s.Root.PaneID != "pane" {
		t.Fatalf("terminal projection changed after moving file tab: %+v", s.Root)
	}
	if err := state.Validate(); err != nil {
		t.Fatal(err)
	}
	if empty, err := s.CloseTab("terminal"); empty || err != nil {
		t.Fatalf("closing the last terminal removed browsing tabs: %t, %v", empty, err)
	}
	if s.Root != nil || len(s.AllPanes()) != 0 {
		t.Fatal("inspection-only session exposed terminal panes")
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var reopened State
	if err := json.Unmarshal(data, &reopened); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := reopened.Sessions[0].Tab("git"); got == nil || got.Kind != GitTab || filepath.Clean(got.Directory) != dir {
		t.Fatalf("Git tab was not restored: %+v", got)
	}
}

func TestMoveTabsKeepsConversationFormsTogether(t *testing.T) {
	session := Session{ActiveTab: "chat", Tabs: []Tab{
		{ID: "terminal"}, {ID: "files", Kind: FilesTab}, {ID: "chat", Kind: ChatTab}, {ID: "git", Kind: GitTab},
	}}
	if err := session.MoveTabs([]string{"terminal", "chat"}, "git"); err != nil {
		t.Fatal(err)
	}
	want := []string{"files", "git", "terminal", "chat"}
	for index, tab := range session.Tabs {
		if tab.ID != want[index] {
			t.Fatalf("tab order after move = %+v", session.Tabs)
		}
	}
	if session.ActiveTab != "chat" {
		t.Fatalf("move changed the active form: %s", session.ActiveTab)
	}
}
