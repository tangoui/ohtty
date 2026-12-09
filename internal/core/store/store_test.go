package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestSaveLoadInterrupted(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	state := model.NewState()
	state.Sessions = []model.Session{{
		ID: "session", Name: "Work", HostID: "local", Dir: dir,
		Root:  &model.Node{ID: "branch", Direction: model.Down, Ratio: .65, First: &model.Node{PaneID: "a"}, Second: &model.Node{PaneID: "b"}},
		Panes: []model.Pane{{ID: "a", Status: model.Running, Command: model.Command{Kind: model.Codex}, LastCommand: "codex"}, {ID: "b", Status: model.Exited, Command: model.Command{Kind: model.Shell}, ExitCode: 7}},
	}}
	if err := s.Save(state); err != nil {
		t.Fatal(err)
	}
	restored, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	got := restored.Sessions[0]
	if got.Dir != dir || got.Root.Ratio != .65 || got.Root.Second.PaneID != "b" || got.Panes[0].Status != model.Interrupted || got.Panes[0].LastCommand != "codex" || got.Panes[1].Status != model.Exited || got.Panes[1].ExitCode != 7 {
		t.Fatalf("unexpected restore: %+v", got)
	}
}

func TestInvalidStoreIsPreserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("truncated"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil {
		t.Fatal("invalid store accepted")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "truncated" {
		t.Fatalf("%q, %v", b, err)
	}
}

func TestSaveFailureKeepsOldState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	state := model.NewState()
	state.Revision = 12
	if err := s.Save(state); err != nil {
		t.Fatal(err)
	}
	state.SchemaVersion = -1
	if err := s.Save(state); err == nil {
		t.Fatal("invalid state accepted")
	}
	got, err := s.Load()
	if err != nil || got.Revision != 12 {
		t.Fatalf("restored %+v, %v", got, err)
	}
}

func TestLegacySettingsDefaultToShellTabs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	old := []byte(`{"schemaVersion":1,"settings":{"agentChoices":{"local":{"agentId":"pi","surface":"terminal"}}},"sessions":[]}`)
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	state, err := db.Load()
	if err != nil {
		t.Fatal(err)
	}
	if state.Settings.NewTabBehavior() != model.NewTabShell || state.Settings.AgentChoices["local"].AgentID != "pi" {
		t.Fatalf("legacy settings: %+v", state.Settings)
	}
}
