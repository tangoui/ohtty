package daemon

import (
	"github.com/tangoui/ohssh/internal/model"
	"os"
	"testing"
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
