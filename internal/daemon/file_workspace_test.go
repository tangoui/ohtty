package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
)

func TestWorkspaceSearch(t *testing.T) {
	dir := t.TempDir()
	fixtureGit(t, dir, "init")
	putWorkspaceFile(t, dir, ".gitignore", "ignored/\n*.tmp\n!keep.tmp\n")
	putWorkspaceFile(t, dir, "ignored/input.go", "needle")
	putWorkspaceFile(t, dir, "nested/.gitignore", "skip.go\n")
	putWorkspaceFile(t, dir, "nested/skip.go", "needle")
	putWorkspaceFile(t, dir, "nested/Configuration.go", "needle\nNotNeedle\n  NEEDLE.\n")
	putWorkspaceFile(t, dir, "keep.tmp", "needle")
	putWorkspaceFile(t, dir, "ignore.tmp", "needle")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	req := ipc.InspectionRequest{Root: dir, Query: "cfg", RespectIgnore: true, HideDotfiles: true}
	names, err := searchWorkspaceFiles(t.Context(), root, req, true, nil)
	if err != nil || len(names.Matches) != 1 {
		t.Fatalf("file names = %+v, %v", names, err)
	}
	if m := names.Matches[0]; string(m.Path) != "nested/Configuration.go" || !reflect.DeepEqual(m.Ranges, []ipc.FileMatchRange{{Start: 0, End: 1}, {Start: 3, End: 4}, {Start: 5, End: 6}}) {
		t.Fatalf("fuzzy match = %+v", m)
	}

	req.Query, req.SearchRegex, req.SearchWholeWord = "nee[d]le", true, true
	var streamed []ipc.FileMatch
	got, err := searchWorkspaceFiles(t.Context(), root, req, false, func(batch []ipc.FileMatch) {
		streamed = append(streamed, batch...)
	})
	if err != nil || len(got.Matches) != 3 || !reflect.DeepEqual(got.Matches, streamed) {
		t.Fatalf("text search = %+v, streamed %+v, %v", got, streamed, err)
	}
	last := got.Matches[2]
	if string(last.Path) != "nested/Configuration.go" || last.Line != 3 || last.Text != "  NEEDLE." || !reflect.DeepEqual(last.Ranges, []ipc.FileMatchRange{{Start: 2, End: 8}}) {
		t.Fatalf("match context = %+v", last)
	}
	req.SearchCase = true
	got, err = searchWorkspaceFiles(t.Context(), root, req, false, nil)
	if err != nil || len(got.Matches) != 2 {
		t.Fatalf("case-sensitive search = %+v, %v", got, err)
	}

	req.Path, req.Query = []byte("nested"), "needle"
	got, err = searchWorkspaceFiles(t.Context(), root, req, false, nil)
	if err != nil || len(got.Matches) != 1 || string(got.Matches[0].Path) != "nested/Configuration.go" {
		t.Fatalf("scoped search = %+v, %v", got, err)
	}
	req.Query = "["
	if _, err := searchWorkspaceFiles(t.Context(), root, req, false, nil); err == nil {
		t.Fatal("invalid expression accepted")
	}
}

func TestWorkspaceSearchCanStopDuringResults(t *testing.T) {
	dir := t.TempDir()
	putWorkspaceFile(t, dir, "results.txt", strings.Repeat("one\n", 300))
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	req := ipc.InspectionRequest{Root: dir, Query: "one", Limit: 3}
	result, err := searchWorkspaceFiles(t.Context(), root, req, false, nil)
	if err != nil || !result.Limited || len(result.Matches) != 3 {
		t.Fatalf("result cap = %+v, %v", result, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req.Limit = 0
	_, err = searchWorkspaceFiles(ctx, root, req, false, func([]ipc.FileMatch) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("stream did not cancel: %v", err)
	}
}

func TestWorkspaceDocumentSaveAndConflict(t *testing.T) {
	dir := t.TempDir()
	path := putWorkspaceFile(t, dir, "edit.txt", "")
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	original, err := readWorkspaceDocument(root, "edit.txt")
	if err != nil || original.Revision == "" || original.ReadOnly != "" || original.Size != 0 {
		t.Fatalf("empty document = %+v, %v", original, err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows os.Stat resolves the file ID by path on the first SameFile call.
	if !os.SameFile(before, before) {
		t.Fatal("could not capture the original file ID")
	}
	data := "first line\r\nsecond line\r\n"
	saved, conflict, err := saveWorkspaceDocument(t.Context(), root, "edit.txt", original.Revision, []byte(data))
	if err != nil || conflict || saved.Revision == original.Revision || string(saved.Data) != data {
		t.Fatalf("save = %+v, %t, %v", saved, conflict, err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) || before.Mode().Perm() != after.Mode().Perm() {
		t.Fatalf("atomic replacement and permissions: same inode = %t, mode = %v", os.SameFile(before, after), after.Mode())
	}
	putWorkspaceFile(t, dir, "edit.txt", "agent's changes")
	disk, conflict, err := saveWorkspaceDocument(t.Context(), root, "edit.txt", saved.Revision, []byte("mine"))
	if err != nil || !conflict || string(disk.Data) != "agent's changes" {
		t.Fatalf("conflict = %+v, %t, %v", disk, conflict, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "agent's changes" {
		t.Fatalf("disk = %q, %v", raw, err)
	}
}

// Run an external edit at the cancellation checkpoint after staging the save.
type saveCheckpointContext struct {
	context.Context
	checkpoint func()
}

func (ctx saveCheckpointContext) Err() error {
	ctx.checkpoint()
	return ctx.Context.Err()
}

func TestWorkspaceDocumentRejectsReplacementDuringSave(t *testing.T) {
	dir := t.TempDir()
	path := putWorkspaceFile(t, dir, "edit.txt", "original")
	replacement := putWorkspaceFile(t, dir, "replacement", "original")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	disk, err := readWorkspaceDocument(root, "edit.txt")
	if err != nil {
		t.Fatal(err)
	}
	replaced := false
	ctx := saveCheckpointContext{t.Context(), func() {
		staged, err := filepath.Glob(filepath.Join(dir, ".ohtty-save-*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(staged) != 0 && !replaced {
			if err := os.Rename(replacement, path); err != nil {
				t.Fatal(err)
			}
			replaced = true
		}
	}}
	_, conflict, err := saveWorkspaceDocument(ctx, root, "edit.txt", disk.Revision, []byte("editor"))
	if !replaced || conflict || err == nil || err.Error() != i18n.NewError("fileWorkspace.changedWhileSaving").Error() {
		t.Fatalf("replaced = %t, conflict = %t, err = %v", replaced, conflict, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "original" {
		t.Fatalf("replacement after save = %q, %v", got, err)
	}
}

func TestWorkspaceDocumentReadOnlyAndRoot(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	putWorkspaceFile(t, dir, "binary", "a\000b")
	putWorkspaceFile(t, dir, "large", strings.Repeat("a", ipc.FileDocumentMax+1))
	locked := putWorkspaceFile(t, dir, "locked", "read only")
	if err := os.Chmod(locked, 0444); err != nil {
		t.Fatal(err)
	}
	putWorkspaceFile(t, outside, "private", "private")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for name, reason := range map[string]string{"binary": "binary", "large": "size", "locked": "permission", ".": "special"} {
		file, err := readWorkspaceDocument(root, name)
		if err != nil || file.ReadOnly != reason {
			t.Errorf("%s reason = %q, %v", name, file.ReadOnly, err)
			continue
		}
		if _, conflict, err := saveWorkspaceDocument(t.Context(), root, name, file.Revision, []byte("new")); err == nil || conflict {
			t.Errorf("save of %s = %t, %v", name, conflict, err)
		}
	}
	for _, path := range []string{"../private", filepath.Join(outside, "private"), ".git/config"} {
		if _, _, err := saveWorkspaceDocument(t.Context(), root, path, "stale", nil); err == nil {
			t.Errorf("accepted out-of-scope path %q", path)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		if _, _, err := saveWorkspaceDocument(t.Context(), root, "link/private", "stale", nil); err == nil {
			t.Fatal("save escaped via symlink")
		}
	}
}

func putWorkspaceFile(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(fmt.Errorf("write %q: %w", path, err))
	}
	return path
}

func TestWorkspaceSearchHonorsIgnoreOutsideGit(t *testing.T) {
	dir := t.TempDir()
	putWorkspaceFile(t, dir, ".gitignore", "scratch/\n")
	putWorkspaceFile(t, dir, "scratch/hidden.txt", "needle")
	putWorkspaceFile(t, dir, "visible.txt", "needle")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	result, err := searchWorkspaceFiles(t.Context(), root, ipc.InspectionRequest{
		Root: dir, Query: "needle", RespectIgnore: true, HideDotfiles: true,
	}, false, nil)
	if err != nil || len(result.Matches) != 1 || string(result.Matches[0].Path) != "visible.txt" {
		t.Fatalf("non-Git folder search = %+v, %v", result, err)
	}
}
