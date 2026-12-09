package daemon

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestFileEditsRespectRootAndDoNotReplaceEntries(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	edit := func(op, path, name, source string) (ipc.ResolvedFilePath, error) {
		t.Helper()
		return editInspectionFile(t.Context(), root, op, ipc.InspectionRequest{Path: []byte(path), Name: []byte(name), Previous: []byte(source)})
	}
	if _, err := edit("createDirectory", ".", "docs", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := edit("createFile", "docs", "draft.md", ""); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("docs/draft.md", []byte("contents"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "..", "a/b", "a\\b", "a\x00b", ".git"} {
		if _, err := edit("createFile", "docs", name, ""); err == nil {
			t.Errorf("created invalid name %q", name)
		}
	}
	for _, path := range []string{"../outside", dir, "docs/../docs", "docs\x00x"} {
		if _, err := edit("createFile", path, "test", ""); err == nil {
			t.Errorf("accepted invalid parent %q", path)
		}
	}
	outside := t.TempDir()
	if err := root.Symlink(outside, "escape"); err == nil {
		if _, err := edit("createFile", "escape", "test", ""); err == nil {
			t.Error("write followed an escaping link")
		}
		if _, err := edit("copyFile", ".", "", "escape"); err == nil {
			t.Error("copy followed an escaping link")
		}
		if _, err := os.Stat(filepath.Join(outside, "test")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("outside root was modified: %v", err)
		}
	}
	if _, err := edit("createFile", "docs", "other.md", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := edit("renameFile", "docs/draft.md", "other.md", ""); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("rename over an existing target: %v", err)
	}
	if _, err := edit("renameFile", "docs/draft.md", "report.md", ""); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"docs/report copy.md", "docs/report copy 2.md"} {
		got, err := edit("copyFile", "docs", "", "docs/report.md")
		if err != nil || string(got.Relative) != want {
			t.Fatalf("copy = %q, %v, want %q", got.Relative, err, want)
		}
		if data, err := root.ReadFile(want); err != nil || string(data) != "contents" {
			t.Fatalf("copied data = %q, %v", data, err)
		}
	}
	if _, err := edit("copyFile", "docs", "", "docs"); err == nil {
		t.Fatal("copy into itself succeeded")
	}
	got, err := edit("copyFile", ".", "", "docs")
	if err != nil || string(got.Relative) != "docs copy" || !got.Directory {
		t.Fatalf("recursive copy = %+v, %v", got, err)
	}
	if data, err := root.ReadFile("docs copy/report.md"); err != nil || string(data) != "contents" {
		t.Fatalf("recursive copy data = %q, %v", data, err)
	}
}
