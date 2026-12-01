package window

import (
	"github.com/tangoui/ohssh/internal/agent"
	"testing"
)

func TestChatPanelsAndComposer(t *testing.T) {
	view := &chatView{}
	view.merge([]agent.ChatEvent{{Seq: 1, ID: "one", Kind: "delta", Item: "item", Text: "hel"}, {Seq: 2, ID: "two", Kind: "delta", Item: "item", Text: "lo"}})
	view.merge([]agent.ChatEvent{{Seq: 2, ID: "two", Kind: "delta", Item: "item", Text: "lo"}, {Seq: 3, ID: "three", Kind: "message", Item: "item", Role: "assistant", Text: "hello"}})
	if len(view.rows) != 1 || view.rows[0].Text != "hello" || view.cursor != 3 {
		t.Fatalf("unexpected rows: %+v", view)
	}
}
