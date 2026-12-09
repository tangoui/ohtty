package window

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestGitWorkbenchViews(t *testing.T) {
	var workbench gitWorkbenchState
	if got := workbench.activeView(); got != gitWorkbenchChanges {
		t.Fatalf("default view = %q", got)
	}
	options := gitWorkbenchOptions()
	if len(options) != 4 || options[0].Value != "changes" || options[1].Value != "history" ||
		options[2].Value != "branches" || options[3].Value != "stash" {
		t.Fatalf("view options = %+v", options)
	}
	w := &Window{}
	if got := w.gitWorkbenchWidth("local:/fixture/a"); got != 280 {
		t.Fatalf("default width = %v", got)
	}
	w.saveGitWorkbenchWidth("local:/fixture/a", 100)
	w.saveGitWorkbenchWidth("ssh:server:/fixture/a", 345)
	if local, remote := w.gitWorkbenchWidth("local:/fixture/a"), w.gitWorkbenchWidth("ssh:server:/fixture/a"); local != 220 || remote != 345 {
		t.Fatalf("worktree widths = %v, %v", local, remote)
	}
}

func TestGitWorkbenchChanges(t *testing.T) {
	status := &ipc.GitStatus{Changes: []ipc.GitChange{
		{Path: []byte("dir/new"), Previous: []byte("dir/old"), Index: "R", Worktree: "M"},
		{Path: []byte("untracked"), Worktree: "?"},
		{Path: []byte("conflict"), Index: "U", Worktree: "U"},
	}}
	groups := gitWorkbenchGroups(status)
	if len(groups) != 3 || len(groups[0].rows) != 1 || len(groups[1].rows) != 2 || len(groups[2].rows) != 1 {
		t.Fatalf("change groups = %+v", groups)
	}
	staged, unstaged := groups[0].rows[0], groups[1].rows[0]
	if !bytes.Equal(staged.selection.Previous, []byte("dir/old")) || len(unstaged.selection.Previous) != 0 ||
		gitRowKey(staged.selection) == gitRowKey(unstaged.selection) {
		t.Fatalf("rename identities = %+v, %+v", staged, unstaged)
	}
	for i := range 10_000 {
		status.Changes = append(status.Changes, ipc.GitChange{Path: []byte(fmt.Sprintf("dir/file-%05d", i)), Worktree: "M"})
	}
	refreshed := gitWorkbenchGroups(status)
	if len(refreshed[1].rows) != 10_002 || gitRowKey(unstaged.selection) != gitRowKey(refreshed[1].rows[0].selection) {
		t.Fatal("refresh lost the selected side or files")
	}
}

func TestGitWorkbenchWriteActions(t *testing.T) {
	sel := gitSelection{Kind: ipc.StagedDiff, Path: []byte("-new"), Previous: []byte("old")}
	req := gitFileWrite(sel, ipc.GitUnstage)
	if req.Action != ipc.GitUnstage || len(req.Paths) != 2 || string(req.Paths[1]) != "old" {
		t.Fatalf("rename request = %+v", req)
	}
	if mode := gitWriteRoute(ipc.GitWriteTerminal, ipc.GitStage); mode != ipc.GitWriteTerminal {
		t.Fatalf("legacy SSH route = %q", mode)
	}
	if mode := gitWriteRoute(ipc.GitWriteTerminal, ipc.GitListUndo); mode != "" {
		t.Fatalf("legacy SSH list = %q", mode)
	}
	hunks := gitRawChangedRows([]byte("@@ -1,2 +1,2 @@\n first\n-old\n\\ No newline at end of file\n+new\n\\ No newline at end of file\n"))
	if len(hunks) != 1 || len(hunks[0]) != 2 || hunks[0][1].id.Line != 3 {
		t.Fatalf("raw patch rows = %+v", hunks)
	}
}
