package window

import (
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestGitCommitComposer(t *testing.T) {
	state := gitCommitDraft{message: strings.Repeat("字", 72)}
	if gitCommitSubjectLong(state.message) || !gitCommitSubjectLong(state.message+"界") {
		t.Fatal("subject length did not count runes")
	}
	if _, ok := state.intent("", 0); ok {
		t.Fatal("commit enabled without staged files")
	}
	request, ok := state.intent("head", 2)
	if !ok || request.Action != ipc.GitCommitChanges || request.Message != state.message || request.Token != "head" {
		t.Fatalf("composer request = %+v, %v", request, ok)
	}
	state.amend = true
	if _, ok := state.intent("head", 0); !ok {
		t.Fatal("message-only amend was disabled")
	}
	state.recordResult(ipc.GitWriteResult{Status: ipc.GitWriteHookRejected, HookOutput: []byte("rejected")})
	if state.message != request.Message || state.hook != "rejected" {
		t.Fatalf("draft or hook output lost: %+v", state)
	}
}
