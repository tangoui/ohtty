package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/store"
)

type composerTestRun struct {
	fakeChatRun
	reject bool
}

func (*composerTestRun) ComposerState() agent.ComposerState {
	return agent.ComposerState{Permissions: []agent.ComposerOption{{ID: "bypassPermissions", Dangerous: true}}}
}

func (r *composerTestRun) PrepareComposer(_ context.Context, _ agent.ComposerSelection) error {
	if r.reject {
		return errors.New("provider refused settings")
	}
	return nil
}

func TestChatComposerSendSnapshot(t *testing.T) {
	run := &composerTestRun{}
	journal := store.NewChatJournal(t.TempDir())
	h := newChatHost(chatHostConfig{ConversationID: "conversation", Instance: "owner", Generation: 4}, run, journal)
	s := agent.ComposerSelection{Permission: "bypassPermissions"}
	request := ipc.ChatRequest{ClientID: "first", Text: "hello", Generation: 4, Composer: &s}
	if err := h.send(t.Context(), request); err == nil || run.sent != 0 {
		t.Fatalf("unconfirmed bypass sent: %v", err)
	}
	request.ComposerConfirmed = true
	run.reject = true
	if err := h.send(t.Context(), request); err == nil || run.sent != 0 {
		t.Fatalf("provider rejected but sent: %v", err)
	}
	page, err := journal.Read("conversation", 0, 10)
	if err != nil || len(page.Events) != 0 {
		t.Fatalf("unsent message recorded: %v %+v", err, page)
	}
	request.ClientID = "second"
	run.reject = false
	for range 2 {
		if err := h.send(t.Context(), request); err != nil {
			t.Fatal(err)
		}
	}
	if run.sent != 1 || run.prompt.Composer == nil || *run.prompt.Composer != s {
		t.Fatalf("sent %+v %d times", run.prompt, run.sent)
	}
}
