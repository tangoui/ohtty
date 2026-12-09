package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func openWriteFixture(t *testing.T, dir string) *gitWriteRepo {
	t.Helper()
	repo, err := openGitWriteRepo(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func expectGitWriteSuccess(t *testing.T, result ipc.GitWriteResult) {
	t.Helper()
	if result.Status != ipc.GitWriteSuccess {
		t.Fatalf("write = %s (%s), %s", result.Status, result.Code, result.Stderr)
	}
}

func readGitFixture(t *testing.T, dir, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readGitIndex(t *testing.T, dir, path string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", "-C", dir, "show", ":"+path)
	cmd.Env = inspectionGitEnv()
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestGitStageFile(t *testing.T) {
	dir := gitFixture(t)
	repo := openWriteFixture(t, dir)
	names := []string{"-option", "[glob]", "plain"}
	if runtime.GOOS != "windows" {
		names = append(names, "name:colon", "new\nline")
	}
	var paths [][]byte
	for _, name := range names {
		fixtureFile(t, dir, name, name)
		paths = append(paths, []byte(name))
	}
	expectGitWriteSuccess(t, repo.write(t.Context(), ipc.GitWriteRequest{Action: ipc.GitStage, Paths: paths}, nil))
	got := strings.Split(fixtureGit(t, dir, "ls-files", "-z"), "\x00")
	for _, name := range names {
		if !slices.Contains(got, name) {
			t.Fatalf("staged paths %q lack %q", got, name)
		}
	}
	expectGitWriteSuccess(t, repo.write(t.Context(), ipc.GitWriteRequest{Action: ipc.GitUnstageAll}, nil))
	if got := fixtureGit(t, dir, "ls-files"); got != "" {
		t.Fatalf("unborn index = %q", got)
	}
	expectGitWriteSuccess(t, repo.write(t.Context(), ipc.GitWriteRequest{Action: ipc.GitStageAll}, nil))
	fixtureGit(t, dir, "commit", "-m", "Initial")
	if err := os.Rename(filepath.Join(dir, "plain"), filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "-option")); err != nil {
		t.Fatal(err)
	}
	rename := [][]byte{[]byte("moved"), []byte("plain")}
	expectGitWriteSuccess(t, repo.write(t.Context(), ipc.GitWriteRequest{Action: ipc.GitStage, Paths: rename}, nil))
	if got := fixtureGit(t, dir, "diff", "--cached", "--name-status"); got != "R100\tplain\tmoved" {
		t.Fatalf("rename = %q", got)
	}
	expectGitWriteSuccess(t, repo.write(t.Context(), ipc.GitWriteRequest{Action: ipc.GitStageAll}, nil))
	if got := fixtureGit(t, dir, "diff", "--cached", "--name-status"); !strings.Contains(got, "D\t-option") {
		t.Fatalf("delete = %q", got)
	}
	expectGitWriteSuccess(t, repo.write(t.Context(), ipc.GitWriteRequest{Action: ipc.GitUnstage, Paths: rename}, nil))
	if got := fixtureGit(t, dir, "diff", "--cached", "--name-status"); got != "D\t-option" {
		t.Fatalf("unstaged rename = %q", got)
	}
}

func fixtureGitDiff(t *testing.T, dir, path string, kind ipc.DiffKind) ipc.GitDiff {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	repo, err := openGit(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	diff, err := repo.diff(t.Context(), root, ipc.InspectionRequest{Path: []byte(path), Diff: kind})
	if err != nil {
		t.Fatal(err)
	}
	return diff
}

func TestGitApplySelection(t *testing.T) {
	for _, tc := range []struct {
		name, head, index, worktree string
		kind                        ipc.DiffKind
		action                      ipc.GitWriteAction
		hunk, line                  int
		wantIndex, wantWorktree     string
	}{
		{"insertion", "base\nold\nend\n", "staged\nold\nend\n", "staged\nnew\nextra\nend\n", ipc.WorktreeDiff, ipc.GitStageSelection, 0, 3, "staged\nold\nextra\nend\n", "staged\nnew\nextra\nend\n"},
		{"deletion CRLF", "one\r\ntwo\r\nthree\r\n", "one\r\ntwo\r\nthree\r\n", "ONE\r\nthree\r\n", ipc.WorktreeDiff, ipc.GitStageSelection, 0, 1, "one\r\nthree\r\n", "ONE\r\nthree\r\n"},
		{"unstage insertion", "base\nend\n", "base\nadded\nextra\nend\n", "base\nadded\nextra\nwork\n", ipc.StagedDiff, ipc.GitUnstageSelection, 0, 1, "base\nextra\nend\n", "base\nadded\nextra\nwork\n"},
		{"discard insertion at EOF", "first\nlast", "first\nlast", "first\nadded\nlast", ipc.WorktreeDiff, ipc.GitDiscardSelection, 0, 1, "first\nlast", "first\nlast"},
		{"untracked insertion", "", "", "one\ntwo\nthree\n", ipc.UntrackedDiff, ipc.GitStageSelection, 0, 1, "two\n", "one\ntwo\nthree\n"},
		{"second hunk", "old\n1\n2\n3\n4\n5\n6\n7\n8\nend\n", "old\n1\n2\n3\n4\n5\n6\n7\n8\nend\n", "new\n1\n2\n3\n4\n5\n6\n7\n8\nEND\n", ipc.WorktreeDiff, ipc.GitStageSelection, 1, -1, "old\n1\n2\n3\n4\n5\n6\n7\n8\nEND\n", "new\n1\n2\n3\n4\n5\n6\n7\n8\nEND\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := gitFixture(t)
			fixtureGit(t, dir, "config", "core.autocrlf", "false")
			if tc.kind != ipc.UntrackedDiff {
				fixtureFile(t, dir, "path", tc.head)
				fixtureGit(t, dir, "add", "path")
				fixtureGit(t, dir, "commit", "-m", "Initial")
				fixtureFile(t, dir, "path", tc.index)
				fixtureGit(t, dir, "add", "path")
			}
			fixtureFile(t, dir, "path", tc.worktree)
			repo := openWriteFixture(t, dir)
			diff := fixtureGitDiff(t, dir, "path", tc.kind)
			req := ipc.GitWriteRequest{Action: tc.action, Paths: [][]byte{[]byte("path")}, Diff: tc.kind, Token: diff.PatchToken, Hunk: tc.hunk}
			if tc.line >= 0 {
				req.Lines = []ipc.GitPatchLine{{Hunk: tc.hunk, Line: tc.line}}
			}
			stale := req
			stale.Token += "changed"
			if result := gitApplySelection(t.Context(), repo, stale); result.Status != ipc.GitWriteConflict {
				t.Fatalf("stale diff = %+v", result)
			}
			if tc.kind != ipc.UntrackedDiff && readGitIndex(t, dir, "path") != tc.index {
				t.Fatal("stale token changed the index")
			}
			if readGitFixture(t, dir, "path") != tc.worktree {
				t.Fatal("stale token changed the worktree")
			}
			if got := gitApplySelection(t.Context(), repo, req); got.Status != ipc.GitWriteSuccess {
				t.Fatalf("apply = %+v, source patch %s", got, diff.Patch)
			}
			if got := readGitIndex(t, dir, "path"); got != tc.wantIndex {
				t.Fatalf("index = %q, want %q\n%s", got, tc.wantIndex, diff.Patch)
			}
			if got := readGitFixture(t, dir, "path"); got != tc.wantWorktree {
				t.Fatalf("worktree = %q, want %q", got, tc.wantWorktree)
			}
		})
	}
}
