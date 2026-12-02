package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/ipc"
)

func TestGitMessageDraft(t *testing.T) {
	draft := gitCommitDraft{message: "original"}
	draft.generation.serial = 7
	draft.applyGitMessage(7, ipc.GitMessageEvent{Token: "first", Status: "streaming", Text: "Draft"})
	if draft.message != "Draft" {
		t.Fatalf("first fragment = %q", draft.message)
	}
	draft.applyGitMessage(7, ipc.GitMessageEvent{Token: "other", Status: "streaming", Text: "wrong"})
	draft.generation.serial++
	draft.applyGitMessage(7, ipc.GitMessageEvent{Token: "first", Status: "streaming", Text: "late"})
	if draft.message != "Draft" {
		t.Fatalf("stopped draft = %q", draft.message)
	}
	draft.message += " edited"
	if draft.message != "Draft edited" {
		t.Fatal("generated draft is not editable")
	}
}
