package window

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func TestFilesAIWorkbenchIndex(t *testing.T) {
	at := time.Unix(100, 0)
	status := &ipc.GitStatus{Repository: true}
	for i, name := range []string{"fourth.go", "third.go", "second.go", "latest.go", "user.go"} {
		source := "exact"
		if name == "user.go" {
			source = "user"
		}
		status.Changes = append(status.Changes, ipc.GitChange{Path: []byte(name), Worktree: "M",
			Attribution: &ipc.FileAttribution{Source: source, Agent: model.Codex, At: at.Add(time.Duration(i) * time.Second)}})
	}
	index := indexFileGitStatus(status)
	want := []string{"latest.go", "second.go", "third.go"}
	if !slices.Equal(index.recentAI, want) {
		t.Fatalf("recent AI files = %v, want %v", index.recentAI, want)
	}
	if value := fileAIStatusText(index.files["latest.go"].attribution, at.Add(2*time.Minute)); !strings.Contains(value, "Codex") || !strings.Contains(value, "1") {
		t.Fatalf("unexpected status text: %s", value)
	}
}
