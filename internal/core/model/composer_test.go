package model

import (
	"encoding/json"
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
)

func TestChatComposerPreferences(t *testing.T) {
	var legacy Conversation
	if err := json.Unmarshal([]byte(`{"ID":"original","draft":"one"}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Composer != (agent.ComposerSelection{}) {
		t.Fatal("old conversations must use CLI defaults")
	}
	state := NewState()
	key := ConversationKey{AgentID: "claude", HostID: "local", ProfileID: "profile", NativeID: "one"}
	selection := agent.ComposerSelection{Model: "sonnet", Effort: "high", Permission: "bypassPermissions"}
	state.RememberComposer(key, selection)
	other := key
	other.NativeID = "two"
	if got := state.InitialComposer(other, ""); got != selection {
		t.Fatalf("new conversation: %+v", got)
	}
	other.ProfileID = "other"
	if got := state.InitialComposer(other, ""); got != (agent.ComposerSelection{}) {
		t.Fatalf("profile leaked: %+v", got)
	}
	if got := state.InitialComposer(other, "original"); got != legacy.Composer {
		t.Fatalf("unknown parent: %+v", got)
	}
	state.Conversations = map[string]Conversation{"original": {ID: "original", Key: key, Composer: selection, ComposerConfirmation: 4}}
	if got := state.InitialComposer(key, "original"); got != selection {
		t.Fatalf("fork preferences: %+v", got)
	}
	next := state.Clone()
	next.RememberComposer(key, agent.ComposerSelection{})
	if got := state.InitialComposer(key, ""); got != selection {
		t.Fatalf("clone mutated source: %+v", got)
	}
}
