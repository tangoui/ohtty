package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestMigrateSessionTabsAndProjectGroups(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(dir, "nested")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := model.NewState()
	for i, root := range []string{dir, child} {
		id := []string{"first", "second"}[i]
		pane := model.Pane{ID: id + "-pane", Command: model.Command{Kind: model.Shell}, Status: model.Running}
		legacy.Sessions = append(legacy.Sessions, model.Session{ID: id, Name: id, HostID: "local", Dir: root, Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}})
	}
	if err := db.Save(legacy); err != nil {
		t.Fatal(err)
	}
	state, err := db.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Groups) != 1 || state.Groups[0].Key != model.ProjectDirectory(dir) {
		t.Fatalf("group migration = %+v", state.Groups)
	}
	for _, session := range state.Sessions {
		tab := session.Tab(session.ActiveTab)
		if session.GroupID != state.Groups[0].ID || len(session.Tabs) != 1 || tab.Root.PaneID != session.ID+"-pane" || tab.Panes[0].Status != model.Interrupted {
			t.Fatalf("tab migration = %+v", session)
		}
	}
	if err := state.RemoveGroup(state.Groups[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Save(state); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Count(data, []byte("\"panes\"")) != 2 {
		t.Fatalf("unexpected duplicated legacy layout: %v", err)
	}
	reloaded, err := db.Load()
	if err != nil || len(reloaded.Groups) != 0 || reloaded.Sessions[0].GroupID != model.Ungrouped {
		t.Fatalf("explicitly ungrouped session was reassigned: %+v %v", reloaded, err)
	}
}
