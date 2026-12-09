package window

import (
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestChatContextDraft(t *testing.T) {
	draft := chatContextDraft("终端", strings.Repeat("中", 13000)+"\x1b")
	if !strings.HasPrefix(draft, "来源：终端\n\n") || !strings.HasSuffix(draft, "…（已截断）") || strings.Contains(draft, "\x1b") {
		t.Fatalf("bad draft (length %d)", len(draft))
	}
	if empty := chatContextDraft("终端", " \n "); empty != "" {
		t.Fatalf("empty quoted: %q", empty)
	}
}

func TestChatDraftKeepsQuotedTerminalOutputOutOfComposer(t *testing.T) {
	const banner = "New version 1.7.0 is available. Run pi update"
	legacy := chatContextDraft("pi · 可见输出", banner)
	var view chatView
	view.restoreChatDraft(model.Conversation{Draft: legacy})
	if view.draft != "" || view.context != legacy {
		t.Fatalf("composer=%q, context=%q", view.draft, view.context)
	}
	view.context = ""
	view.restoreChatDraft(model.Conversation{Draft: legacy})
	if view.context != "" {
		t.Fatal("refresh restored a context attachment the user removed")
	}
	var ordinary chatView
	ordinary.restoreChatDraft(model.Conversation{Draft: banner})
	if ordinary.draft != banner || ordinary.context != "" {
		t.Fatal("an ordinary user draft was interpreted as captured output")
	}
}
