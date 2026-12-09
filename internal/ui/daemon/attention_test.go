package daemon

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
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

func TestOpenAttentionResolvesTargetIndependentlyOfReadState(t *testing.T) {
	for _, tc := range []struct {
		name, pane, tab, key, wantTab, wantPane string
		seq, current                            uint64
		unread, wantUnread                      bool
	}{
		{name: "pane", pane: "p", key: "p", seq: 1, current: 1, unread: true, wantTab: "terminal", wantPane: "p"},
		{name: "SSH pane", pane: "r", tab: "ssh", key: "r", seq: 1, current: 1, unread: true, wantTab: "ssh", wantPane: "r"},
		{name: "chat", tab: "chat", key: "chat", seq: 1, current: 1, unread: true, wantTab: "chat"},
		{name: "legacy chat", pane: "chat", key: "chat", seq: 1, current: 1, unread: true, wantTab: "chat"},
		{name: "already read", pane: "p", key: "p", seq: 1, current: 1, wantTab: "terminal", wantPane: "p"},
		{name: "expired", pane: "p", key: "p", seq: 1, wantTab: "terminal", wantPane: "p"},
		{name: "newer event", pane: "p", key: "p", seq: 1, current: 2, unread: true, wantUnread: true, wantTab: "terminal", wantPane: "p"},
		{name: "invalid sequence", pane: "p", key: "p", seq: 99, current: 2, unread: true, wantUnread: true, wantTab: "terminal", wantPane: "p"},
		{name: "closed pane", pane: "closed", tab: "terminal", key: "p", seq: 1, current: 1, unread: true, wantUnread: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			db, err := store.Open(filepath.Join(dir, "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			state := model.NewState()
			p := model.Pane{ID: "p", Command: model.Command{Kind: model.Shell}, Status: model.Exited}
			state.SSHHosts = []model.SSHHost{{ID: "host", Host: "localhost", Name: "Fixture", User: "test", Port: 22, Auth: "agent"}}
			state.Conversations = map[string]model.Conversation{"conversation": {
				ID: "conversation", CWD: dir, Key: model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "test"},
			}}
			state.Sessions = []model.Session{{ID: "s", Name: "Session", HostID: "local", Dir: dir, ActiveTab: "terminal", Tabs: []model.Tab{
				{ID: "terminal", Kind: model.TerminalTab, Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{p}},
				{ID: "chat", Kind: model.ChatTab, ConversationID: "conversation"},
				{ID: "ssh", Kind: model.SSHTab, HostID: "host", Root: &model.Node{PaneID: "r"}, Panes: []model.Pane{{ID: "r", Status: model.Exited, Command: model.Command{Kind: model.Shell}}}},
			}}}
			if tc.current != 0 {
				state.Attention.Sequence = tc.current
				state.Attention.Latest = map[string]model.AttentionEvent{tc.key: {SessionID: "s", PaneID: tc.key, Sequence: tc.current, Unread: tc.unread}}
			}
			if err := db.Save(state); err != nil {
				t.Fatal(err)
			}
			d := &Daemon{store: db, state: state}
			session, tab, pane := d.OpenAttention("s", tc.tab, tc.pane, tc.seq)
			if session != "s" || tab != tc.wantTab || pane != tc.wantPane {
				t.Fatalf("target = (%q, %q, %q), want (s, %q, %q)", session, tab, pane, tc.wantTab, tc.wantPane)
			}
			if unread := d.Attention().Latest[tc.key].Unread; unread != tc.wantUnread {
				t.Fatalf("unread = %v, want %v", unread, tc.wantUnread)
			}
		})
	}
}

func TestNotificationReadAndClearPreserveNewerEvents(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	state := model.NewState()
	state.Sessions = []model.Session{{ID: "s", Name: "Session", HostID: "local", Dir: dir,
		Root: &model.Node{ID: "split", Direction: model.Across, Ratio: .5,
			First: &model.Node{PaneID: "p"}, Second: &model.Node{PaneID: "q"}},
		Panes: []model.Pane{
			{ID: "p", Command: model.Command{Kind: model.Codex}, Status: model.Running},
			{ID: "q", Command: model.Command{Kind: model.Codex}, Status: model.Running},
		}}}
	state.Attention.Publish(model.AttentionEvent{SessionID: "s", PaneID: "p", Reason: model.Done}, false)
	state.Attention.Publish(model.AttentionEvent{SessionID: "s", PaneID: "q", Reason: model.Answer}, false)
	d := &Daemon{store: db, state: state}
	if err := d.updateNotifications(1, false); err != nil {
		t.Fatal(err)
	}
	alerts := d.Attention()
	if list := alerts.Notifications(); len(list) != 2 || list[0].PaneID != "q" || !list[0].Unread || list[1].Unread {
		t.Fatalf("after mark all read: %+v", list)
	}
	if err := d.updateNotifications(1, true); err != nil {
		t.Fatal(err)
	}
	alerts = d.Attention()
	if list := alerts.Notifications(); len(list) != 1 || list[0].PaneID != "q" || !list[0].Unread {
		t.Fatalf("after clearing existing notifications: %+v", list)
	}
	if event := alerts.Latest["p"]; event.Reason != model.Done || event.Unread {
		t.Fatalf("clear discarded the completed pane status: %+v", event)
	}
}
