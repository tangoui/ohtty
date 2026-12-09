package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func filesAITestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func TestFilesAIAttributionWindow(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	filesAITestGit(t, dir, "init")
	start := time.Unix(200, 0)
	for _, name := range []string{"exact.go", "start.go", "end.go", "late.go"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("untracked"), 0600); err != nil {
			t.Fatal(err)
		}
		at := start
		switch name {
		case "end.go":
			at = start.Add(time.Second)
		case "exact.go", "late.go":
			at = start.Add(2 * time.Second)
		}
		if err := os.Chtimes(filepath.Join(dir, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	round := filesAIRound{CWD: dir, SessionID: "a", Start: start, End: start.Add(time.Second), Exact: []string{filepath.Join(dir, "exact.go")}}
	got := sampleFilesAIAttribution(t.Context(), round)
	if got.marks["exact.go"] != "exact" || got.marks["start.go"] != "window" || got.marks["end.go"] != "window" || len(got.marks) != 3 {
		t.Fatalf("unexpected marks: %+v", got.marks)
	}
	round.Others = []filesAIInterval{{SessionID: "b", Start: start, End: round.End, Directories: []string{dir}}}
	if got := sampleFilesAIAttribution(t.Context(), round); len(got.marks) != 1 || got.marks["exact.go"] != "exact" {
		t.Fatalf("overlap suppressed exact or retained window: %+v", got.marks)
	}
}

func TestFilesAIUserSaveWins(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	filesAITestGit(t, dir, "init")
	db, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, term := filesAIRoundFixture(t, db, dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	d.filesAI.state.Panes[term.paneID] = store.FilesAIPane{Instance: term.instance}
	at := time.Now()
	round := filesAIRound{PaneID: term.paneID, Instance: term.instance, Agent: model.Claude, Start: at.Add(-time.Second), End: at, CWD: dir}
	round.attribution = filesAIAttribution{root: dir, marks: map[string]string{"file.go": "exact"}}
	d.recordFilesAIUserSave(context.Background(), root, "file.go", at)
	d.commitFilesAIRound(round, nil)
	got := d.filesAI.state.Repositories[dir]
	if len(got) != 1 || got[0].Source != "user" {
		t.Fatalf("exact path overwrote the editor save: %+v", got)
	}
}

func TestFilesAIGitExpiry(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := filesAIRoundFixture(t, db, dir)
	d.filesAI.state.Repositories[dir] = []store.FileAIMark{
		{Path: []byte("sub/expired"), Source: "exact", Sequence: 1},
		{Path: []byte("sub/current"), Source: "window", Sequence: 2},
		{Path: []byte("submarine/file"), Source: "exact", Sequence: 1},
		{Path: []byte("sub/new"), Source: "exact", Sequence: 3},
	}
	got := d.reconcileFilesAIStatus(dir, "sub/", ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{{Path: []byte("current")}}}, 2)
	if len(got) != 1 || got["current"].Source != "window" || len(d.filesAI.state.Repositories[dir]) != 3 {
		t.Fatalf("scope or generation mismatch: %+v %+v", got, d.filesAI.state.Repositories[dir])
	}
}
