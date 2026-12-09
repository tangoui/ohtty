package daemon

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func TestRenameSessionPersists(t *testing.T) {
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "state.json"))
	state := model.NewState()
	state.Sessions = []model.Session{{ID: "s", Name: "Original", HostID: "local", Dir: dir, Root: &model.Node{PaneID: "pane"}, Panes: []model.Pane{{ID: "pane", Command: model.Command{Kind: model.Shell}, Status: model.Exited}}}}
	if err := db.Save(state); err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown(context.Background())
	if result := d.mutate(ipc.Control{Op: "renameSession", SessionID: "s", Name: " Renamed "}); result.Error != "" {
		t.Fatal(result.Error)
	}
	loaded, err := db.Load()
	if err != nil || loaded.Sessions[0].Name != "Renamed" {
		t.Fatalf("%+v %v", loaded, err)
	}
}
