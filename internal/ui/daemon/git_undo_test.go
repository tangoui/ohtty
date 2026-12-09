package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func undoFixture(t *testing.T) (string, *gitWriteRepo) {
	t.Helper()
	dir := gitFixture(t)
	repo := openWriteFixture(t, dir)
	repo.undo = newGitUndoStore(t.TempDir(), time.Now)
	return dir, repo
}

func TestGitUndoTracked(t *testing.T) {
	dir, repo := undoFixture(t)
	fixtureGit(t, dir, "config", "core.autocrlf", "false")
	fixtureFile(t, dir, "path", "first\nold\nlast\n")
	fixtureGit(t, dir, "add", "path")
	fixtureGit(t, dir, "commit", "-m", "Initial")
	fixtureFile(t, dir, "path", "first\nstaged\nlast\n")
	fixtureGit(t, dir, "add", "path")
	before := "first\nlocal\nextra\nlast\n"
	fixtureFile(t, dir, "path", before)
	if err := os.Chmod(filepath.Join(dir, "path"), 0700); err != nil {
		t.Fatal(err)
	}

	req := ipc.GitWriteRequest{Action: ipc.GitDiscardFile, Paths: [][]byte{[]byte("path")}}
	result := repo.write(t.Context(), req, nil)
	expectGitWriteSuccess(t, result)
	if got := readGitFixture(t, dir, "path"); result.UndoID == "" || got != "first\nstaged\nlast\n" {
		t.Fatalf("discard result = %+v, worktree = %q", result, got)
	}
	restore := ipc.GitWriteRequest{Action: ipc.GitRestoreUndo, UndoID: result.UndoID}
	expectGitWriteSuccess(t, repo.write(t.Context(), restore, nil))
	if got := readGitFixture(t, dir, "path"); got != before {
		t.Fatalf("restored bytes = %q", got)
	}
	info, err := os.Stat(filepath.Join(dir, "path"))
	wantMode := os.FileMode(0700)
	if runtime.GOOS == "windows" {
		wantMode = 0666 // Windows Chmod preserves only the read-only attribute.
	}
	if err != nil || info.Mode().Perm() != wantMode {
		t.Fatalf("restored mode = %v, %v", info, err)
	}
	if got := readGitIndex(t, dir, "path"); got != "first\nstaged\nlast\n" {
		t.Fatalf("index = %q", got)
	}

	result = repo.write(t.Context(), req, nil)
	expectGitWriteSuccess(t, result)
	restore.UndoID = result.UndoID
	fixtureFile(t, dir, "outside-editor", "replacement")
	if err := os.Rename(filepath.Join(dir, "outside-editor"), filepath.Join(dir, "path")); err != nil {
		t.Fatal(err)
	}
	if got := repo.write(t.Context(), restore, nil); got.Status != ipc.GitWriteConflict ||
		readGitFixture(t, dir, "path") != "replacement" {
		t.Fatalf("restore replaced external edit: %+v", got)
	}

	fixtureFile(t, dir, "path", before)
	diff := fixtureGitDiff(t, dir, "path", ipc.WorktreeDiff)
	result = repo.write(t.Context(), ipc.GitWriteRequest{
		Action: ipc.GitDiscardSelection, Paths: req.Paths, Token: diff.PatchToken, Diff: ipc.WorktreeDiff,
		Lines: []ipc.GitPatchLine{{Hunk: 0, Line: 3}},
	}, nil)
	expectGitWriteSuccess(t, result)
	if got := readGitFixture(t, dir, "path"); got != "first\nlocal\nlast\n" {
		t.Fatalf("partial discard = %q", got)
	}
	restore.UndoID = result.UndoID
	expectGitWriteSuccess(t, repo.write(t.Context(), restore, nil))
	if got := readGitFixture(t, dir, "path"); got != before {
		t.Fatalf("partial restore = %q", got)
	}
}

func TestGitUndoTrashAndRetention(t *testing.T) {
	dir, repo := undoFixture(t)
	trash := filepath.Join(t.TempDir(), "trashed")
	dataDir := t.TempDir()
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	repo.undo = newGitUndoStore(dataDir, func() time.Time { return now })
	repo.trash = func(_ context.Context, path string) (string, error) {
		return trash, os.Rename(path, trash)
	}
	fixtureFile(t, dir, "untracked", "\x00binary")
	discard := ipc.GitWriteRequest{Action: ipc.GitDiscardFile, Paths: [][]byte{[]byte("untracked")}}
	got := repo.write(t.Context(), discard, nil)
	expectGitWriteSuccess(t, got)
	if data, err := os.ReadFile(trash); err != nil || string(data) != "\x00binary" {
		t.Fatalf("trash = %q, %v", data, err)
	}
	restore := ipc.GitWriteRequest{Action: ipc.GitRestoreUndo, UndoID: got.UndoID}
	fixtureFile(t, dir, "untracked", "occupied")
	if got := repo.write(t.Context(), restore, nil); got.Status != ipc.GitWriteConflict {
		t.Fatalf("occupied trash restore = %+v", got)
	}
	if err := os.Remove(filepath.Join(dir, "untracked")); err != nil {
		t.Fatal(err)
	}
	expectGitWriteSuccess(t, repo.write(t.Context(), restore, nil))
	if got := readGitFixture(t, dir, "untracked"); got != "\x00binary" {
		t.Fatalf("restored trash = %q", got)
	}

	var first string
	for i := range 21 {
		id, err := repo.undo.prepare(repo.undoKey(), []byte("path"), gitFileSnapshot{})
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.undo.finish(id, gitFileSnapshot{}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = id
		}
		now = now.Add(time.Second)
	}
	repo.undo = newGitUndoStore(dataDir, func() time.Time { return now })
	entries, err := repo.undo.list(repo.undoKey())
	if err != nil || len(entries) != 20 || entries[19].ID == first {
		t.Fatalf("retained entries = %v, %v", entries, err)
	}
	now = now.Add(7 * 24 * time.Hour)
	entries, err = repo.undo.list(repo.undoKey())
	if err != nil || len(entries) != 0 {
		t.Fatalf("expired entries = %v, %v", entries, err)
	}
}

func TestGitUndoFailure(t *testing.T) {
	dir, repo := undoFixture(t)
	fixtureFile(t, dir, "path", "original")
	action := ipc.GitWriteRequest{Action: ipc.GitDiscardFile, Paths: [][]byte{[]byte("path")}}
	base := t.TempDir()
	fixtureFile(t, base, "git-undo", "blocks directory")
	repo.undo = newGitUndoStore(base, time.Now)
	called := false
	repo.trash = func(context.Context, string) (string, error) {
		called = true
		return "", errors.New("trash fixture failed")
	}
	if got := repo.write(t.Context(), action, nil); got.Status == ipc.GitWriteSuccess || called || readGitFixture(t, dir, "path") != "original" {
		t.Fatalf("failed backup launched trash: %+v", got)
	}
	repo.undo = newGitUndoStore(t.TempDir(), time.Now)
	if got := repo.write(t.Context(), action, nil); got.Status == ipc.GitWriteSuccess || !called || !strings.Contains(string(got.Stderr), "trash fixture failed") {
		t.Fatalf("trash failure = %+v", got)
	}
	entries, err := repo.undo.list(repo.undoKey())
	if err != nil || len(entries) != 1 || !entries[0].Pending {
		t.Fatalf("pending records = %v, %v", entries, err)
	}
}
