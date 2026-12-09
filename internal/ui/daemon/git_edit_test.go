package daemon

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestGitWorktreeEditConflict(t *testing.T) {
	dir := gitFixture(t)
	repo := openWriteFixture(t, dir)
	file := filepath.Join(dir, "edit")
	fixtureFile(t, dir, "edit", "old!")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	paths := [][]byte{[]byte("edit")}
	read, save := ipc.GitWriteRequest{Action: ipc.GitReadWorktree, Paths: paths},
		ipc.GitWriteRequest{Action: ipc.GitSaveWorktree, Paths: paths}
	loaded := repo.write(t.Context(), read, nil)
	expectGitWriteSuccess(t, loaded)
	fixtureFile(t, dir, "replace", "next")
	if err := os.Chtimes(filepath.Join(dir, "replace"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "replace"), file); err != nil {
		t.Fatal(err)
	}
	save.Token = loaded.Token
	conflict := repo.write(t.Context(), save, strings.NewReader("mine"))
	if conflict.Status != ipc.GitWriteConflict || conflict.Token == "" || readGitFixture(t, dir, "edit") != "next" {
		t.Fatalf("external-change response = %+v", conflict)
	}
	reloaded := repo.write(t.Context(), read, nil)
	expectGitWriteSuccess(t, reloaded)
	if reloaded.Token != conflict.Token || string(reloaded.Data) != "next" {
		t.Fatalf("reload = %+v", reloaded)
	}
	save.Token, save.Confirmed = conflict.Token, true
	fixtureFile(t, dir, "edit", "changed again")
	conflict = repo.write(t.Context(), save, strings.NewReader("mine"))
	if conflict.Status != ipc.GitWriteConflict || readGitFixture(t, dir, "edit") != "changed again" {
		t.Fatalf("second external change = %+v", conflict)
	}
	save.Token = conflict.Token
	expectGitWriteSuccess(t, repo.write(t.Context(), save, strings.NewReader("mine")))
	if got := readGitFixture(t, dir, "edit"); got != "mine" {
		t.Fatalf("saved = %q", got)
	}
	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		fixtureFile(t, outside, "outside", "external")
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "outside"), file); err != nil {
			t.Fatal(err)
		}
		if result := repo.write(t.Context(), save, strings.NewReader("overwrite")); result.Status == ipc.GitWriteSuccess ||
			readGitFixture(t, outside, "outside") != "external" {
			t.Fatalf("symlink write = %+v", result)
		}
	}
}

func TestGitWorktreeEditBytes(t *testing.T) {
	dir := gitFixture(t)
	repo := openWriteFixture(t, dir)
	fixtureFile(t, dir, "path", "staged")
	fixtureGit(t, dir, "add", "path")
	fixtureFile(t, dir, "path", "first\r\nlast")
	if err := os.Chmod(filepath.Join(dir, "path"), 0700); err != nil {
		t.Fatal(err)
	}
	read := ipc.GitWriteRequest{Action: ipc.GitReadWorktree, Paths: [][]byte{[]byte("path")}}
	loaded := repo.write(t.Context(), read, nil)
	expectGitWriteSuccess(t, loaded)
	if string(loaded.Data) != "first\r\nlast" {
		t.Fatalf("loaded = %q", loaded.Data)
	}
	save := ipc.GitWriteRequest{Action: ipc.GitSaveWorktree, Paths: read.Paths, Token: loaded.Token}
	expectGitWriteSuccess(t, repo.write(t.Context(), save, strings.NewReader("other\r\ntail")))
	info, err := os.Stat(filepath.Join(dir, "path"))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0700) ||
		readGitFixture(t, dir, "path") != "other\r\ntail" || readGitIndex(t, dir, "path") != "staged" {
		t.Fatalf("saved bytes/mode/index = %v, %v", info, err)
	}
	for _, data := range [][]byte{{'a', 0, 'b'}, bytes.Repeat([]byte("a"), (6<<20)+1)} {
		fixtureFile(t, dir, "path", string(data))
		result := repo.write(t.Context(), read, nil)
		if result.Status == ipc.GitWriteSuccess || len(result.Data) != 0 {
			t.Fatalf("binary or oversized response = %s, %d", result.Status, len(result.Data))
		}
	}
}

func TestGitIgnoreLiteralPath(t *testing.T) {
	dir := gitFixture(t)
	repo := openWriteFixture(t, dir)
	const target = "# note [a].txt "
	const similar = "# note a.txt "
	fixtureFile(t, dir, target, "one")
	fixtureFile(t, dir, similar, "two")
	fixtureFile(t, dir, ".gitignore", "# existing")
	req := ipc.GitWriteRequest{Action: ipc.GitIgnorePath, Paths: [][]byte{[]byte(target)}}
	expectGitWriteSuccess(t, repo.write(t.Context(), req, nil))
	first := readGitFixture(t, dir, ".gitignore")
	expectGitWriteSuccess(t, repo.write(t.Context(), req, nil))
	check := exec.CommandContext(t.Context(), "git", "-C", dir, "check-ignore", "--", target, similar)
	check.Env = append(inspectionGitEnv(), "GIT_LITERAL_PATHSPECS=0")
	if got, err := check.CombinedOutput(); err != nil || string(got) != target+"\n" {
		t.Fatalf("ignored = %q, %v", got, err)
	}
	if got := readGitFixture(t, dir, ".gitignore"); got != first || !strings.HasPrefix(got, "# existing\n") {
		t.Fatalf("gitignore = %q", got)
	}
	if got := fixtureGit(t, dir, "ls-files"); got != "" {
		t.Fatalf("ignore staged paths = %q", got)
	}
}
