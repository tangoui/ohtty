package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestGitDiscoveryDepthSkipsAndRoot(t *testing.T) {
	base := t.TempDir()
	makeRepo := func(relative string) {
		t.Helper()
		dir := filepath.Join(base, filepath.FromSlash(relative))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		fixtureGit(t, dir, "init", "-b", "main")
	}
	for _, dir := range []string{"repo", "first/second/third", "first/second/third/fourth", "node_modules/dist", "ignored/repo", ".hidden/repo"} {
		makeRepo(dir)
	}
	out := gitFixture(t)
	if err := os.Symlink(out, filepath.Join(base, "escape")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(base, "repo"), filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	progress := 0
	result := discoverRepositories(t.Context(), root, []string{"ignored"}, func(ipc.GitRepositoryEntry) { progress++ })
	var paths []string
	for _, entry := range result.Entries {
		paths = append(paths, string(entry.Path))
		if entry.Branch != "main" || entry.Kind != "repository" {
			t.Errorf("unexpected repository metadata: %+v", entry)
		}
	}
	if want := []string{"first/second/third", "repo"}; !reflect.DeepEqual(paths, want) || result.Limited || progress != len(want) {
		t.Fatalf("scan returned %v, limited=%t, %d streamed entries", paths, result.Limited, progress)
	}
}

func TestGitDiscoveryCount(t *testing.T) {
	base := t.TempDir()
	// Exercise the discovery budget independently of the speed of Git processes.
	t.Setenv("PATH", base)
	for i := range discoveryCount + 1 {
		if err := os.MkdirAll(filepath.Join(base, fmt.Sprint(i), ".git"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	result := discoverRepositories(t.Context(), root, nil, nil)
	if len(result.Entries) != discoveryCount || !result.Limited {
		t.Fatalf("scan returned %d repositories, limited=%t", len(result.Entries), result.Limited)
	}
}

func TestGitDiscoveryWorktreesAndSubmodules(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(base, "main")
	if err := os.Mkdir(main, 0700); err != nil {
		t.Fatal(err)
	}
	submodule := gitFixture(t)
	fixtureGit(t, submodule, "commit", "--allow-empty", "-m", "Submodule root")
	fixtureGit(t, main, "init", "-b", "main")
	fixtureGit(t, main, "-c", "protocol.file.allow=always", "submodule", "add", "--", submodule, "module")
	fixtureGit(t, main, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false", "commit", "-m", "Repository root")
	fixtureGit(t, main, "worktree", "add", "-b", "linked-branch", filepath.Join(base, "linked"))
	fixtureGit(t, main, "worktree", "add", "-b", "outside", filepath.Join(t.TempDir(), "outside"))
	fixtureFile(t, filepath.Join(base, "linked"), "new", "change")
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	result := discoverRepositories(t.Context(), root, nil, nil)
	kinds := make(map[string]string)
	for _, entry := range result.Entries {
		kinds[string(entry.Path)] = entry.Kind
		if string(entry.Path) == "linked" && (entry.Branch != "linked-branch" || entry.Changes != 1) {
			t.Errorf("unexpected worktree details: %+v", entry)
		}
	}
	want := map[string]string{"main": "repository", "linked": "worktree", "main/module": "submodule"}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	repo, err := openGit(t.Context(), main)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := listWorktrees(t.Context(), repo, root)
	if err != nil || len(entries) != 2 || string(entries[1].Path) != "linked" {
		t.Fatalf("scoped worktrees = %+v, %v", entries, err)
	}
}

func TestDiscoverySkipsProtectedHomeFolders(t *testing.T) {
	dir := t.TempDir()
	for _, repo := range []string{"Downloads/inside", "projects/app"} {
		if err := os.MkdirAll(filepath.Join(dir, repo, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	found := discoverRepositoriesSkipping(context.Background(), root, nil, protectedHomeDirectories, nil)
	var paths []string
	for _, entry := range found.Entries {
		paths = append(paths, string(entry.Path))
	}
	if slices.ContainsFunc(paths, func(p string) bool { return strings.Contains(p, "Downloads") }) {
		t.Fatalf("scanned a protected folder: %v", paths)
	}
	if !slices.ContainsFunc(paths, func(p string) bool { return strings.Contains(p, "projects") }) {
		t.Fatalf("missed an ordinary repository: %v", paths)
	}
	if skips := discoveryTopLevelSkips(filepath.Join(dir, "projects")); skips != nil {
		t.Fatalf("skips outside the home directory: %v", skips)
	}
}
