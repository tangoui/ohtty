package window

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestFileGitIndex(t *testing.T) {
	for _, tt := range []struct {
		index, worktree, code string
		kind                  ipc.DiffKind
	}{
		{"", "M", "M", ipc.WorktreeDiff},
		{"A", "", "A", ipc.StagedDiff},
		{"", "?", "A", ipc.UntrackedDiff},
		{"M", "D", "D", ipc.WorktreeDiff},
		{"D", "", "D", ipc.StagedDiff},
		{"R", "", "R", ipc.StagedDiff},
		{"M", "U", "U", ipc.WorktreeDiff},
		{"M", "M", "M", ipc.WorktreeDiff},
	} {
		raw := "a/b/raw\xff.go"
		index := indexFileGitStatus(&ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{
			{Path: []byte(raw), Index: tt.index, Worktree: tt.worktree, Previous: []byte("a/old.go")},
			{Path: []byte("../sibling"), Worktree: "M"},
			{Path: []byte("/outside"), Worktree: "M"},
			{Path: []byte("."), Worktree: "M"},
			{Path: []byte("nested/"), Worktree: "?"},
			{Path: []byte("submodule"), Worktree: "M", Submodule: "S.M."},
		}})
		mark, found := index.files[raw]
		if !index.repository || !found || len(index.files) != 1 || mark.code != tt.code ||
			mark.selection.Kind != tt.kind || string(mark.selection.Path) != raw {
			t.Fatalf("%q/%q: wrong index %+v", tt.index, tt.worktree, index)
		}
		if tt.code == "R" && string(mark.selection.Previous) != "a/old.go" {
			t.Fatalf("rename previous path: %q", mark.selection.Previous)
		}
		if !maps.Equal(index.ancestors, map[string]struct{}{"a": {}, "a/b": {}}) {
			t.Fatalf("ancestor keys: %v", index.ancestors)
		}
	}
}

func TestFileGitSelectionAtRoot(t *testing.T) {
	root := t.TempDir()
	fileRoot := filepath.Join(root, "internal")
	input := gitSelection{Path: []byte("pkg/old.go"), Previous: []byte("gone.go"), Kind: ipc.StagedDiff}
	got, ok := fileGitSelectionAtRoot(fileRoot, root, input)
	if !ok || got.Kind != ipc.StagedDiff || string(got.Path) != "internal/pkg/old.go" || string(got.Previous) != "internal/gone.go" {
		t.Fatalf("incorrect rebased selection: %+v", got)
	}
	if _, ok := fileGitSelectionAtRoot(fileRoot, filepath.Join(root, "other"), input); ok {
		t.Fatal("accepted unrelated repository")
	}
	input.Path = []byte("../sibling.go")
	if _, ok := fileGitSelectionAtRoot(fileRoot, root, input); ok {
		t.Fatal("accepted path outside file root")
	}
}

func TestFileGitRefresh(t *testing.T) {
	var state fileGitState
	now := time.Unix(1, 0)
	state.schedule(now)
	state.schedule(now.Add(time.Millisecond))
	if state.take(now, false) || !state.take(now.Add(gitRefreshDelay), false) || state.take(now.Add(time.Second), false) {
		t.Fatal("refresh should coalesce and consume the deadline once")
	}
	state.schedule(now)
	if state.take(now.Add(time.Second), true) || !state.take(now.Add(time.Second), false) {
		t.Fatal("an event during a request must remain pending")
	}

	state.apply(inspectionReply{err: errors.New("Git output limit exceeded")})
	if !state.limited || state.index.repository {
		t.Fatal("output limit should disable Git marks")
	}
	state.apply(inspectionReply{data: &ipc.InspectionResult{Status: &ipc.GitStatus{Repository: true}}})
	if state.limited || !state.index.repository || len(state.index.files) != 0 {
		t.Fatal("clean repository should recover")
	}
	state.apply(inspectionReply{err: context.DeadlineExceeded})
	if state.limited || state.index.repository {
		t.Fatal("timeout is distinct from output limit")
	}
	state.apply(inspectionReply{data: &ipc.InspectionResult{Status: &ipc.GitStatus{}}})
	if state.index.repository {
		t.Fatal("non-repository should not advertise Git marks")
	}

	for _, caps := range []uint64{ipc.GitV1, ipc.FilesWorkbenchV1, ipc.GitV1 | ipc.FilesWorkbenchV1} {
		w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: caps}}}
		w.view.session, w.inspection.session, w.inspection.page = "session", "session", filesPage
		w.inspection.files.root.Path = t.TempDir()
		w.updateGitVersions(map[string]uint64{"session": 2})
		pending := w.inspection.files.git.due
		if pending.IsZero() == (caps == ipc.GitV1|ipc.FilesWorkbenchV1) {
			t.Fatalf("version scheduling with capabilities %#x: %v", caps, pending)
		}
		if w.inspection.timer != nil {
			w.inspection.timer.Stop()
		}
		w.inspection.files.git.due = time.Time{}
		w.updateGitVersions(map[string]uint64{"session": 1})
		w.updateGitVersions(map[string]uint64{"session": 2})
		if !w.inspection.files.git.due.IsZero() {
			t.Fatal("older or repeated revisions must not schedule a request")
		}
	}
}
