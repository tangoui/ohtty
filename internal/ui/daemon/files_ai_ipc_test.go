package daemon

import (
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func TestFilesAIGitStatusProjection(t *testing.T) {
	status := ipc.GitStatus{Changes: []ipc.GitChange{{Path: []byte("abc")}, {Path: []byte("other")}}}
	at := time.Unix(10, 0)
	projectFilesAIStatus(&status, map[string]store.FileAIMark{"abc": {
		Path: []byte("abc"), Agent: model.Codex, SessionID: "private", At: at, Source: "exact",
	}})
	got := status.Changes[0].Attribution
	if got == nil || got.Agent != model.Codex || !got.At.Equal(at) || got.Source != "exact" || status.Changes[1].Attribution != nil {
		t.Fatalf("wrong projection: %+v", got)
	}
	stripUnsupportedFilesAI(&status, ipc.GitV1|ipc.FilesWorkbenchV1)
	if status.Changes[0].Attribution != nil {
		t.Fatal("unnegotiated attribution was emitted")
	}
}
