package daemon

import (
	"os"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestChatHandoffNoExitProof(t *testing.T) {
	pane := model.Pane{Status: model.Running, Agent: model.Codex, AgentID: "12345678-1234-1234-1234-123456789012"}
	if _, err := handoffPaneIdentity(pane); err == nil {
		t.Fatal("running source admitted")
	}
	pane.Status = model.Exited
	if key, err := handoffPaneIdentity(pane); err != nil || key.NativeID != pane.AgentID {
		t.Fatalf("exit not admitted: %+v %v", key, err)
	}
}
func TestChatHandoffWriterLock(t *testing.T) {
	key := model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "fixture", NativeID: "thread-test-" + t.Name()}
	path, err := chatWriterLock(key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	release, err := lockHostFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if alternate, err := lockHostFile(path, false); err == nil {
		alternate()
		t.Fatal("second writer admitted")
	}
}

func TestChatHandoffExternalOwnerAndPIDReuse(t *testing.T) {
	key := model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "fixture", NativeID: "native"}
	state := model.State{Sessions: []model.Session{{HostID: "local", Panes: []model.Pane{{ID: "other", Agent: model.Codex, AgentID: "native", Status: model.Running}}}}}
	if !liveTerminalWriter(state, key, "source") {
		t.Fatal("missing live writer")
	}
	state.Sessions[0].Panes[0].AgentProfile = "another-profile"
	if liveTerminalWriter(state, key, "source") {
		t.Fatal("distinct profile was treated as the same writer")
	}
	state.Sessions[0].Panes[0].AgentProfile = ""
	state.Sessions[0].Panes[0].Status = model.Exited
	if liveTerminalWriter(state, key, "source") {
		t.Fatal("exited source was treated as live")
	}
}

func TestHandoffReusesDedicatedPaneWithoutReplacingShell(t *testing.T) {
	key := model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "profile", NativeID: "0184aae7-fae2-4a24-9b04-85afe3ab7052"}
	conversation := model.Conversation{ID: "conversation", Key: key}
	pane := model.Pane{ID: "agent", Agent: model.Codex, AgentID: key.NativeID, AgentProfile: key.ProfileID,
		ConversationID: conversation.ID, Command: model.Command{Kind: model.AgentTool, AgentName: key.AgentID}, Status: model.Exited}
	session := model.Session{ID: "workspace", Tabs: []model.Tab{{ID: "split", Kind: model.TerminalTab, Panes: []model.Pane{
		{ID: "shell", Command: model.Command{Kind: model.Shell}, ConversationID: conversation.ID, Status: model.Exited},
		pane,
	}}}}
	found := handoffTerminalPane(&session, conversation)
	if found == nil || found.ID != pane.ID {
		t.Fatalf("wrong target for existing split: %+v", found)
	}
	session.Tabs[0].Panes[1].Status = model.Running
	if found := handoffTerminalPane(&session, conversation); found != nil {
		t.Fatalf("would replace a running or ordinary shell pane: %+v", found)
	}
}

func TestClosingOneConversationFormKeepsTheOtherOwnerRecoverable(t *testing.T) {
	key := model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "profile", NativeID: "0184aae7-fae2-4a24-9b04-85afe3ab7052"}
	conversation := model.Conversation{ID: "conversation", Key: key,
		Owner: model.ConversationOwner{Surface: "chat", Instance: "chat-writer", Generation: 3}}
	state := model.State{Conversations: map[string]model.Conversation{conversation.ID: conversation},
		Sessions: []model.Session{{Tabs: []model.Tab{
			{ID: "terminal", Kind: model.TerminalTab, Panes: []model.Pane{
				{ID: "pane", AgentID: key.NativeID, AgentProfile: key.ProfileID, ConversationID: conversation.ID,
					Status: model.Exited, Command: model.Command{Kind: model.Codex}},
			}},
			{ID: "chat", Kind: model.ChatTab, ConversationID: conversation.ID},
		}}}}
	closed, err := markChatClosed(&state, state.Sessions[0].Tab("chat"))
	if err != nil || closed.Owner.Instance != "chat-writer" ||
		state.Conversations[conversation.ID].Owner != (model.ConversationOwner{Surface: "terminal", Instance: "pane", Generation: 4}) {
		t.Fatalf("chat close lost the retained terminal: %+v, %v", state.Conversations, err)
	}
	if err := markTerminalFormClosed(&state, "pane"); err != nil {
		t.Fatal(err)
	}
	if got := state.Conversations[conversation.ID].Owner; got != (model.ConversationOwner{Surface: "chat", Generation: 5}) {
		t.Fatalf("terminal close did not preserve a recoverable chat: %+v", got)
	}
}
