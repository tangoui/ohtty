package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func gitCommitHookFixture(t *testing.T, dir, name, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell hooks require a POSIX fixture")
	}
	fixtureGit(t, dir, "config", "core.hooksPath", "custom-hooks")
	hooks := filepath.Join(dir, "custom-hooks")
	if err := os.MkdirAll(hooks, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, name), []byte("#!/bin/sh\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestGitCommitHookRetry(t *testing.T) {
	dir := gitFixture(t)
	repo := openWriteFixture(t, dir)
	fixtureFile(t, dir, "file", "sample")
	fixtureGit(t, dir, "add", "file")
	gitCommitHookFixture(t, dir, "commit-msg", "echo blocked >&2\nprintf x >> attempts\nexit 3\n")
	request := ipc.GitWriteRequest{Action: ipc.GitCommitChanges, Message: "Change a file"}
	for range 2 {
		result := gitCommit(t.Context(), repo, request)
		if result.Status != ipc.GitWriteHookRejected || !strings.Contains(string(result.HookOutput), "blocked") {
			t.Fatalf("hook rejection = %+v", result)
		}
	}
	if got := readGitFixture(t, dir, "attempts"); got != "xx" {
		t.Fatalf("hook attempts = %q", got)
	}
	skip := request
	skip.SkipHooks = true
	if got := gitCommit(t.Context(), repo, skip); got.Status == ipc.GitWriteSuccess {
		t.Fatal("bypass ran without confirmation")
	}
	skip.Confirmed = true
	expectGitWriteSuccess(t, gitCommit(t.Context(), repo, skip))
	if got := fixtureGit(t, dir, "config", "core.hooksPath"); got != "custom-hooks" {
		t.Fatalf("hook preference = %q", got)
	}

	fixtureFile(t, dir, "file", "more")
	fixtureGit(t, dir, "add", "file")
	if err := os.Remove(filepath.Join(dir, "custom-hooks", "commit-msg")); err != nil {
		t.Fatal(err)
	}
	gitCommitHookFixture(t, dir, "post-commit", "echo post-hook-failed >&2\nexit 5\n")
	expectGitWriteSuccess(t, gitCommit(t.Context(), repo, request))
	fixtureFile(t, dir, "file", "signed")
	fixtureGit(t, dir, "add", "file")
	fixtureGit(t, dir, "config", "commit.gpgSign", "true")
	fixtureGit(t, dir, "config", "gpg.program", filepath.Join(t.TempDir(), "missing signer"))
	if got := gitCommit(t.Context(), repo, request); got.Status != ipc.GitWriteFailure {
		t.Fatalf("signing result = %+v", got)
	}
	request.Message = " \n"
	if got := gitCommit(t.Context(), repo, request); got.Status != ipc.GitWriteFailure || got.Code != "commit-message-empty" {
		t.Fatalf("empty commit = %+v", got)
	}
}

func TestGitCommitAmendAndSoftUndo(t *testing.T) {
	dir := gitFixture(t)
	repo := openWriteFixture(t, dir)
	fixtureFile(t, dir, "file", "base")
	fixtureGit(t, dir, "add", "file")
	fixtureGit(t, dir, "commit", "-m", "Initial")
	head := fixtureGit(t, dir, "rev-parse", "HEAD")
	if got := gitCommit(t.Context(), repo, ipc.GitWriteRequest{Action: ipc.GitSoftUndoCommit, Token: head}); got.Status == ipc.GitWriteSuccess {
		t.Fatal("initial commit was undone")
	}
	fixtureFile(t, dir, "file", "index")
	fixtureGit(t, dir, "add", "file")
	expectGitWriteSuccess(t, gitCommit(t.Context(), repo, ipc.GitWriteRequest{Action: ipc.GitCommitChanges, Message: "Subject\n\nBody"}))
	msg := gitCommit(t.Context(), repo, ipc.GitWriteRequest{Action: ipc.GitCommitMessage})
	if msg.Status != ipc.GitWriteSuccess || strings.TrimSpace(msg.Message) != "Subject\n\nBody" || msg.Head == head {
		t.Fatalf("commit message = %+v", msg)
	}
	amend := ipc.GitWriteRequest{Action: ipc.GitCommitChanges, Amend: true, Message: "Replacement", Token: head}
	if got := gitCommit(t.Context(), repo, amend); got.Status != ipc.GitWriteConflict {
		t.Fatalf("stale amend = %+v", got)
	}
	amend.Token = msg.Head
	expectGitWriteSuccess(t, gitCommit(t.Context(), repo, amend))
	amended := fixtureGit(t, dir, "rev-parse", "HEAD")
	fixtureFile(t, dir, "file", "staged again")
	fixtureGit(t, dir, "add", "file")
	fixtureFile(t, dir, "file", "local")
	expectGitWriteSuccess(t, gitCommit(t.Context(), repo, ipc.GitWriteRequest{Action: ipc.GitSoftUndoCommit, Token: amended}))
	if fixtureGit(t, dir, "rev-parse", "HEAD") != head ||
		readGitIndex(t, dir, "file") != "staged again" || readGitFixture(t, dir, "file") != "local" {
		t.Fatal("soft undo changed the wrong Git state")
	}
}

func TestGitCommitSSH(t *testing.T) {
	dir := gitFixture(t)
	fixtureFile(t, dir, "file", "content")
	fixtureGit(t, dir, "add", "file")
	gitCommitHookFixture(t, dir, "pre-commit", "sleep 4\necho remote-rejected >&2\nexit 2\n")
	result := remoteGitRequest(t, dir, ipc.GitWriteRequest{Action: ipc.GitCommitChanges, Message: "Remote commit"}, nil)
	if result.Status != ipc.GitWriteHookRejected || !strings.Contains(string(result.HookOutput), "remote-rejected") {
		t.Fatalf("remote result = %+v", result)
	}
}
