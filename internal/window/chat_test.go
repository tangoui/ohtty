package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/model"
)

func TestChatPanelsAndComposer(t *testing.T) {
	view := &chatView{}
	view.merge([]agent.ChatEvent{{Seq: 1, ID: "one", Kind: "delta", Item: "item", Text: "hel"}, {Seq: 2, ID: "two", Kind: "delta", Item: "item", Text: "lo"}})
	view.merge([]agent.ChatEvent{{Seq: 2, ID: "two", Kind: "delta", Item: "item", Text: "lo"}, {Seq: 3, ID: "three", Kind: "message", Item: "item", Role: "assistant", Text: "hello"}})
	if len(view.rows) != 1 || view.rows[0].Text != "hello" || view.cursor != 3 {
		t.Fatalf("unexpected rows: %+v", view)
	}
}

func TestReadOnlyTerminalHistoryTitlesChatTab(t *testing.T) {
	const id = "history"
	w := Window{}
	view := w.chatView(id)
	view.mergeTerminalHistory([]agent.ChatEvent{{Seq: 1, Kind: "history-message", Role: "assistant", Text: "Opening"}})
	view.mergeTerminalHistory([]agent.ChatEvent{
		{Seq: 2, Kind: "history-message", Role: "user", Text: "这是一条超过十六个字的终端消息测试示例"},
		{Seq: 3, Kind: "message", Role: "user", Text: "Follow-up"},
	})
	tab := model.Tab{Kind: model.ChatTab, ConversationID: id}
	if title := w.tabTitle(model.Session{}, tab); title != "这是一条超过十六个字的终端消息测…" {
		t.Fatalf("chat tab title = %q", title)
	}
}
