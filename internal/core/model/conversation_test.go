package model

import "testing"

func TestConversationKeyScope(t *testing.T) {
	s := NewState()
	one := ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "profile-a", NativeID: "same"}
	two := one
	two.ProfileID = "profile-b"
	s.Conversations = map[string]Conversation{"one": {ID: "one", Key: one, CWD: t.TempDir()}, "two": {ID: "two", Key: two, CWD: t.TempDir()}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	duplicate := s.Conversations["two"]
	duplicate.Key = one
	s.Conversations["two"] = duplicate
	if s.Validate() == nil {
		t.Fatal("duplicate scoped provider identity")
	}
}

func TestChatLegacyClientProjection(t *testing.T) {
	s := NewState()
	dir := t.TempDir()
	s.Conversations = map[string]Conversation{"c": {ID: "c", Key: ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "profile-a"}, CWD: dir}}
	s.Sessions = []Session{{ID: "s", Name: "Workspace", Dir: dir, HostID: "local", ActiveTab: "chat", Tabs: []Tab{
		{ID: "term", Kind: TerminalTab, Root: &Node{PaneID: "p"}, Panes: []Pane{{ID: "p", Command: Command{Kind: Shell}, Status: Exited}}},
		{ID: "chat", Kind: ChatTab, ConversationID: "c"},
	}}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	legacy := s.WithoutChats()
	if legacy.Session("s").ActiveTab != "term" || len(legacy.Conversations) != 0 || legacy.Session("s").Tab("chat") != nil {
		t.Fatalf("legacy projection: %+v", legacy)
	}
	if s.Session("s").Tab("chat") == nil {
		t.Fatal("original chat lost")
	}
	delete(s.Conversations, "c")
	if s.Validate() == nil {
		t.Fatal("orphan chat tab accepted")
	}
}
