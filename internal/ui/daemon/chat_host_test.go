package daemon

import (
	"context"
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

type fakeChatRun struct {
	sent   int
	prompt agent.Prompt
}

func (*fakeChatRun) Events() <-chan agent.ChatEvent { return nil }
func (r *fakeChatRun) Send(_ context.Context, prompt agent.Prompt) error {
	r.sent++
	r.prompt = prompt
	return nil
}
func (*fakeChatRun) Interrupt(context.Context) error               { return nil }
func (*fakeChatRun) Resolve(context.Context, agent.Decision) error { return nil }
func (*fakeChatRun) Release(context.Context) error                 { return nil }
func (*fakeChatRun) Fork(context.Context) (string, error)          { return "child", nil }
func (*fakeChatRun) PID() int                                      { return 7 }

func TestChatHostDoesNotResendClientMessage(t *testing.T) {
	run := &fakeChatRun{}
	host := newChatHost(chatHostConfig{ConversationID: "conversation", Instance: "instance", Generation: 1}, run, store.NewChatJournal(t.TempDir()))
	request := ipc.ChatRequest{ClientID: "message", Text: "look at tests", Generation: 1}
	if err := host.send(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if err := host.send(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if run.sent != 1 {
		t.Fatalf("sent %d times", run.sent)
	}
}

func TestChatHostRestoresApproval(t *testing.T) {
	host := newChatHost(chatHostConfig{ConversationID: "conversation", Instance: "instance", Generation: 1}, &fakeChatRun{}, store.NewChatJournal(t.TempDir()))
	if err := host.record(agent.ChatEvent{ID: "one", Kind: "approval", Request: "confirm", Choices: []string{"allow", "deny"}}); err != nil {
		t.Fatal(err)
	}
	snapshot := host.snapshot()
	if len(snapshot.Pending) != 1 || snapshot.Pending[0].Request != "confirm" || snapshot.Cursor != 1 {
		t.Fatalf("%+v", snapshot)
	}
	if err := host.answer(context.Background(), ipc.ChatRequest{RequestID: "confirm", Generation: 2, Decision: "allow"}); err == nil {
		t.Fatal("stale response accepted")
	}
	if err := host.answer(context.Background(), ipc.ChatRequest{RequestID: "confirm", Generation: 1, Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
	if err := host.answer(context.Background(), ipc.ChatRequest{RequestID: "confirm", Generation: 1, Decision: "allow"}); err == nil {
		t.Fatal("answer replayed")
	}
}

func TestChatHostRecordsQuotedOutputAsContext(t *testing.T) {
	const conversation = "conversation"
	const quoted = "来源：pi · 可见输出\n\nNew version 1.7.0 is available. Run pi update"
	journal := store.NewChatJournal(t.TempDir())
	run := &fakeChatRun{}
	host := newChatHost(chatHostConfig{ConversationID: conversation, Instance: "instance", Generation: 1}, run, journal)
	request := ipc.ChatRequest{ClientID: "message", Text: "解释输出\n\n" + quoted, Context: quoted, Generation: 1}
	if err := host.send(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if run.prompt.Text != request.Text {
		t.Fatalf("provider lost the explicitly attached context")
	}
	page, err := journal.Read(conversation, 0, 10)
	if err != nil || len(page.Events) != 2 {
		t.Fatalf("read journal: %v (%d events)", err, len(page.Events))
	}
	event := page.Events[1]
	if event.Kind != "user" || event.Text != "解释输出" || event.Context != quoted {
		t.Fatalf("quoted output was recorded in the message body: %+v", event)
	}
}

func TestChatHistoryLocalizesConversationLockError(t *testing.T) {
	const conversation, legacy = "conversation", "对话已被另一进程持有"
	journal := store.NewChatJournal(t.TempDir())
	events := []agent.ChatEvent{
		{ID: "conversation-lock:fixture", Kind: "error", Text: legacy},
		{ID: "provider-error", Kind: "error", Text: legacy},
	}
	if _, err := journal.Append(conversation, events); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{chatJournal: journal, state: model.State{
		Conversations: map[string]model.Conversation{conversation: {ID: conversation}},
	}}
	request := ipc.ChatRequest{ConversationID: conversation}
	for language, want := range map[i18n.Language]string{
		i18n.Chinese: legacy,
		i18n.English: "Another process owns this conversation.",
	} {
		d.state.Settings.Language = language
		result := d.chatHistory(request)
		if result.Error != "" || result.Chat == nil || len(result.Chat.Events) != 2 {
			t.Fatalf("read chat history: %+v", result)
		}
		got := result.Chat.Events
		if got[0].Text != want || got[1].Text != legacy {
			t.Fatalf("%s: got %q and %q", language, got[0].Text, got[1].Text)
		}
	}
}
