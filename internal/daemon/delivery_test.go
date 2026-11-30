package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/ohssh/internal/store"
)

type testNotifier struct {
	sent    chan model.AttentionEvent
	removed chan string
}

func (n testNotifier) Send(_ string, e model.AttentionEvent, _ bool) (string, error) {
	n.sent <- e
	return "system-1", nil
}
func (n testNotifier) Remove(id string) error { n.removed <- id; return nil }

func TestNotificationReadWithdrawal(t *testing.T) {
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "state.json"))
	s := model.NewState()
	s.Sessions = []model.Session{{ID: "s", Name: "Demo", HostID: "local", Dir: dir, Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Exited, Command: model.Command{Kind: model.Shell}}}}}
	if err := db.Save(s); err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown(context.Background())
	n := testNotifier{make(chan model.AttentionEvent, 1), make(chan string, 1)}
	go d.RunNotifications(n)
	if err := d.publishAttention(model.AttentionEvent{SessionID: "s", PaneID: "p", Reason: model.Approval}); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-n.sent:
		if e.Sequence != 1 {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("notification not sent")
	}
	if err := d.readAttention("p", 1); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-n.removed:
		if id != "system-1" {
			t.Fatal(id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("notification not withdrawn")
	}
}
