package daemon

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func gitFixture(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	dir := t.TempDir()
	fixtureGit(t, dir, "init", "-b", "main")
	fixtureGit(t, dir, "config", "user.name", "Fixture")
	fixtureGit(t, dir, "config", "user.email", "fixture@example.invalid")
	fixtureGit(t, dir, "config", "commit.gpgSign", "false")
	return dir
}

func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = inspectionGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func fixtureFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestGitPorcelain(t *testing.T) {
	const oid = "0000000000000000000000000000000000000000"
	raw := []byte("# branch.oid " + oid + "\x00# branch.head main\x00# branch.upstream origin/main\x00# branch.ab +2 -3\x00" +
		"1 MM N... 100644 100644 100644 " + oid + " " + oid + " plain\x00" +
		"2 R. N... 100644 100644 100644 " + oid + " " + oid + " R100 new\nname\x00old name\x00" +
		"u UU N... 100644 100644 100644 100644 " + oid + " " + oid + " " + oid + " conflict\x00" +
		"1 .M SCMU 160000 160000 160000 " + oid + " " + oid + " child\x00? -new\x00")
	status, err := parseGitStatus(raw, "")
	if err != nil || status.Branch != "main" || status.Upstream != "origin/main" || status.Ahead != 2 || status.Behind != 3 || len(status.Changes) != 5 {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if status.Changes[0].Index != "M" || status.Changes[0].Worktree != "M" ||
		string(status.Changes[1].Path) != "new\nname" || string(status.Changes[1].Previous) != "old name" ||
		status.Changes[2].Worktree != "U" || status.Changes[3].Submodule != "SCMU" || status.Changes[4].Worktree != "?" {
		t.Fatalf("changes = %+v", status.Changes)
	}
}

func TestGitHistoryPaginationTracksHeadAndPath(t *testing.T) {
	dir := gitFixture(t)
	for _, update := range []struct{ path, data, subject string }{
		{"file.txt", "first\n", "First"}, {"other.txt", "other\n", "Other"}, {"file.txt", "first\nsecond\n", "Second"},
	} {
		fixtureFile(t, dir, update.path, update.data)
		fixtureGit(t, dir, "add", ".")
		fixtureGit(t, dir, "commit", "-m", update.subject, "-m", "Message body")
	}
	repo, err := openGit(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	request := ipc.InspectionRequest{Path: []byte("file.txt"), Limit: 1}
	first, err := repo.history(t.Context(), request)
	if err != nil || len(first.Commits) != 1 || first.Commits[0].Subject != "Second" || !first.More || first.Head == "" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	request.Offset, request.HistoryHead = 1, first.Head
	next, err := repo.history(t.Context(), request)
	if err != nil || len(next.Commits) != 1 || next.Commits[0].Subject != "First" || next.More {
		t.Fatalf("second page = %+v, %v", next, err)
	}
	detail, changes, err := repo.commitDetail(t.Context(), first.Commits[0].ID)
	if err != nil || detail.Message != "Second\n\nMessage body" || len(changes) != 1 || changes[0].Added != 1 || changes[0].Removed != 0 {
		t.Fatalf("commit detail = %+v, %+v, %v", detail, changes, err)
	}
	fixtureGit(t, dir, "commit", "--allow-empty", "-m", "New HEAD")
	changed, err := repo.history(t.Context(), request)
	if err != nil || !changed.Reset || changed.Head == first.Head || len(changed.Commits) != 1 || changed.Commits[0].Subject != "Second" {
		t.Fatalf("history after HEAD changed = %+v, %v", changed, err)
	}
}

func TestGitDiffIgnoreWhitespace(t *testing.T) {
	dir := gitFixture(t)
	fixtureFile(t, dir, "file", "line one\n")
	fixtureGit(t, dir, "add", ".")
	fixtureGit(t, dir, "commit", "-m", "Initial")
	fixtureFile(t, dir, "file", "  line   one\n")
	repo, err := openGit(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	request := ipc.InspectionRequest{Diff: ipc.WorktreeDiff, Path: []byte("file")}
	plain, err := repo.diff(t.Context(), root, request)
	if err != nil || plain.Added != 1 || plain.Removed != 1 {
		t.Fatalf("normal diff = %+v, %v", plain, err)
	}
	request.IgnoreWhitespace = true
	ignored, err := repo.diff(t.Context(), root, request)
	if err != nil || len(ignored.Patch) != 0 || ignored.Added != 0 || ignored.Removed != 0 {
		t.Fatalf("whitespace-only diff = %+v, %v", ignored, err)
	}
}

func TestGitReadOnlyViews(t *testing.T) {
	ctx := t.Context()
	dir := gitFixture(t)
	repo, err := openGit(ctx, dir)
	if err != nil || !repo.exists {
		t.Fatalf("open repository: %+v, %v", repo, err)
	}
	status, err := repo.status(ctx)
	if err != nil || !status.Unborn || len(status.Changes) != 0 {
		t.Fatalf("unborn status: %+v, %v", status, err)
	}
	commits, err := repo.commits(ctx, 30)
	if err != nil || len(commits) != 0 {
		t.Fatalf("unborn log: %+v, %v", commits, err)
	}
	fixtureFile(t, dir, "file.go", "before\n")
	fixtureGit(t, dir, "add", "--", "file.go")
	fixtureGit(t, dir, "commit", "-m", "Root commit")
	fixtureFile(t, dir, "file.go", "staged\n")
	fixtureGit(t, dir, "add", "--", "file.go")
	fixtureFile(t, dir, "file.go", "worktree\n")
	fixtureFile(t, dir, "-new", "untracked\n")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	indexPath := filepath.Join(dir, ".git", "index")
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	status, err = repo.status(ctx)
	if err != nil || len(status.Changes) != 2 || status.Changes[0].Index != "M" || status.Changes[0].Worktree != "M" {
		t.Fatalf("status: %+v, %v", status, err)
	}
	commits, err = repo.commits(ctx, 30)
	if err != nil || len(commits) != 1 || commits[0].Subject != "Root commit" {
		t.Fatalf("log: %+v, %v", commits, err)
	}
	changes, err := repo.commitFiles(ctx, commits[0].ID)
	if err != nil || len(changes) != 1 || changes[0].Index != "A" || string(changes[0].Path) != "file.go" {
		t.Fatalf("root commit files: %+v, %v", changes, err)
	}
	assertGitDiff(t, ctx, repo, root, ipc.StagedDiff, "file.go", "", "before\n", "staged\n")
	assertGitDiff(t, ctx, repo, root, ipc.WorktreeDiff, "file.go", "", "staged\n", "worktree\n")
	assertGitDiff(t, ctx, repo, root, ipc.UntrackedDiff, "-new", "", "", "untracked\n")
	assertGitDiff(t, ctx, repo, root, ipc.CommitDiff, "file.go", commits[0].ID, "", "before\n")
	after, err := os.ReadFile(indexPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("inspecting changed the index")
	}
	plain, err := openGit(ctx, t.TempDir())
	if err != nil || plain.exists {
		t.Fatalf("non-repository: %+v, %v", plain, err)
	}
}

func assertGitDiff(t *testing.T, ctx context.Context, repo gitRepository, root *os.Root, kind ipc.DiffKind, path, commit, before, after string) {
	t.Helper()
	got, err := repo.diff(ctx, root, ipc.InspectionRequest{Path: []byte(path), Diff: kind, Commit: commit})
	if err != nil || string(got.Before) != before || string(got.After) != after || !bytes.Contains(got.Patch, []byte("@@")) {
		t.Fatalf("%s diff: %+v, %v", kind, got, err)
	}
}

func TestGitIgnoreKeepsTrackedFiles(t *testing.T) {
	dir := gitFixture(t)
	fixtureFile(t, dir, "tracked.tmp", "track me\n")
	fixtureGit(t, dir, "add", "tracked.tmp")
	fixtureFile(t, dir, ".gitignore", "*.tmp\n")
	fixtureFile(t, dir, "hidden.tmp", "ignore me\n")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	result, err := listDirectory(t.Context(), root, ".", directoryOptions{respectIgnore: true})
	if err != nil || len(result.Entries) != 2 || string(result.Entries[1].Name) != "tracked.tmp" {
		t.Fatalf("filtered list = %+v, %v", result, err)
	}
}

func TestGitDisablesRepositoryFilters(t *testing.T) {
	dir := gitFixture(t)
	fixtureFile(t, dir, ".gitattributes", "*.go filter=fixture\n")
	fixtureFile(t, dir, "file.go", "old\n")
	fixtureGit(t, dir, "add", ".")
	fixtureGit(t, dir, "commit", "-m", "Root")
	fixtureGit(t, dir, "config", "filter.fixture.clean", "false")
	fixtureGit(t, dir, "config", "filter.fixture.required", "true")
	fixtureFile(t, dir, "file.go", "new text\n")
	repo, err := openGit(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	status, err := repo.status(t.Context())
	if err != nil || len(status.Changes) != 1 {
		t.Fatalf("guarded status: %+v, %v", status, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	assertGitDiff(t, t.Context(), repo, root, ipc.WorktreeDiff, "file.go", "", "old\n", "new text\n")
}

func TestGitSessionSubdirectoryAndCommitRename(t *testing.T) {
	dir := gitFixture(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	fixtureFile(t, dir, "outside.txt", "outside\n")
	fixtureFile(t, sub, "old name", "same content\n")
	fixtureGit(t, dir, "add", ".")
	fixtureGit(t, dir, "commit", "-m", "Root")
	fixtureGit(t, dir, "mv", "sub/old name", "sub/-new name")
	fixtureFile(t, dir, "outside.txt", "unrelated edit\n")
	repo, err := openGit(t.Context(), sub)
	if err != nil {
		t.Fatal(err)
	}
	status, err := repo.status(t.Context())
	if err != nil || len(status.Changes) != 1 || status.Changes[0].Index != "R" ||
		string(status.Changes[0].Path) != "-new name" || string(status.Changes[0].Previous) != "old name" {
		t.Fatalf("scoped status = %+v, %v", status, err)
	}
	fixtureGit(t, dir, "commit", "-m", "Rename")
	id := fixtureGit(t, dir, "rev-parse", "HEAD")
	files, err := repo.commitFiles(t.Context(), id)
	if err != nil || len(files) != 1 || files[0].Index != "R" || string(files[0].Path) != "-new name" {
		t.Fatalf("scoped commit files = %+v, %v", files, err)
	}
	root, err := os.OpenRoot(sub)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	got, err := repo.diff(t.Context(), root, ipc.InspectionRequest{Diff: ipc.CommitDiff, Commit: id, Path: files[0].Path, Previous: files[0].Previous})
	if err != nil || !bytes.Contains(got.Patch, []byte("rename from")) || !bytes.Equal(got.Before, got.After) {
		t.Fatalf("rename diff = %+v, %v", got, err)
	}
	if _, err := repo.diff(t.Context(), root, ipc.InspectionRequest{Diff: ipc.WorktreeDiff, Path: []byte("../outside.txt")}); err == nil {
		t.Fatal("outside path accepted")
	}
}

func TestGitReportsSubmoduleChanges(t *testing.T) {
	submodule := gitFixture(t)
	fixtureFile(t, submodule, "file", "original\n")
	fixtureGit(t, submodule, "add", ".")
	fixtureGit(t, submodule, "commit", "-m", "Root")
	parent := gitFixture(t)
	fixtureGit(t, parent, "-c", "protocol.file.allow=always", "submodule", "add", "--", submodule, "module")
	fixtureGit(t, parent, "commit", "-m", "Add module")
	fixtureFile(t, filepath.Join(parent, "module"), "file", "changed\n")
	fixtureFile(t, filepath.Join(parent, "module"), "extra", "untracked\n")
	repo, err := openGit(t.Context(), parent)
	if err != nil {
		t.Fatal(err)
	}
	status, err := repo.status(t.Context())
	if err != nil || len(status.Changes) != 1 || status.Changes[0].Submodule != "S.MU" || status.Changes[0].Worktree != "M" {
		t.Fatalf("submodule status = %+v, %v", status, err)
	}
}

func TestGitBranchReadsLinkedWorktree(t *testing.T) {
	dir := gitFixture(t)
	fixtureGit(t, dir, "commit", "--allow-empty", "-m", "Root")
	linked := filepath.Join(t.TempDir(), "linked")
	fixtureGit(t, dir, "worktree", "add", "-b", "topic/ui", linked)
	repo, err := openGit(t.Context(), linked)
	if err != nil {
		t.Fatal(err)
	}
	status, err := repo.status(t.Context())
	if err != nil || status.Branch != "topic/ui" {
		t.Fatalf("linked status = %+v, %v", status, err)
	}
}
