package daemon

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/ohtty/internal/store"
)

func TestAttentionSequenceSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "state.json"))
	state := model.NewState()
	state.Sessions = []model.Session{{ID: "s", Name: "Session", HostID: "local", Dir: dir, Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Command: model.Command{Kind: model.Shell}, Status: model.Exited}}}}
	if err := db.Save(state); err != nil {
		t.Fatal(err)
	}
	first, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := model.AttentionEvent{SessionID: "s", PaneID: "p", Reason: model.Approval}
	if err := first.publishAttention(e); err != nil {
		t.Fatal(err)
	}
	if err := first.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	second, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Shutdown(context.Background())
	if list := second.Attention().Unread(); len(list) != 1 || list[0].Sequence != 1 ||
		list[0].HostID != "local" || list[0].TabID != "s-tab" {
		t.Fatalf("%+v", list)
	}
	e.Reason = model.Done
	if err := second.publishAttention(e); err != nil {
		t.Fatal(err)
	}
	if err := second.readAttention("p", 1); err != nil {
		t.Fatal(err)
	}
	if a := second.Attention(); a.Sequence != 2 || len(a.Unread()) != 1 {
		t.Fatalf("%+v", a)
	}
	if err := second.readAttention("p", 2); err != nil {
		t.Fatal(err)
	}
	if len(second.Attention().Unread()) != 0 {
		t.Fatal("new event still unread")
	}
	if rev := second.State().Revision; rev != 1 {
		t.Fatalf("attention changed layout revision: %d", rev)
	}
}
