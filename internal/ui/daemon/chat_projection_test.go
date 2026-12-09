package daemon

import (
	"context"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"path/filepath"
	"testing"
)

func TestChatLegacyClientMutation(t *testing.T) {
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "state.json"))
	s := model.NewState()
	s.Conversations = map[string]model.Conversation{"c": {ID: "c", Key: model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "profile"}, CWD: dir}}
	s.Sessions = []model.Session{{ID: "s", Name: "Workspace", HostID: "local", Dir: dir, ActiveTab: "chat", Tabs: []model.Tab{
		{ID: "files", Kind: model.FilesTab, Directory: dir}, {ID: "chat", Kind: model.ChatTab, ConversationID: "c"},
	}}}
	if err := db.Save(s); err != nil {
		t.Fatal(err)
	}
	daemon, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Shutdown(context.Background())
	if got := daemon.control(nil, nil, 0, ipc.Control{Op: "closeSession", SessionID: "s"}); got.Error == "" {
		t.Fatal("legacy client closed hidden chat")
	}
	if got := daemon.control(nil, nil, 0, ipc.Control{Op: "closeTabs", SessionID: "s", IDs: []string{"files"}}); got.Error != "" {
		t.Fatal(got.Error)
	}
	if daemon.State().Sessions[0].Tab("chat") == nil {
		t.Fatal("hidden chat removed")
	}
	if got := daemon.control(nil, nil, 0, ipc.Control{Op: "list"}); got.State == nil || len(got.State.Sessions) != 0 {
		t.Fatalf("chat-only session exposed: %+v", got)
	}
}
