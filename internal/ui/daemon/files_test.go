package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestFilePreviewLimitsAndTypes(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, tc := range []struct {
		name              string
		input             []byte
		binary, truncated bool
		length            int
	}{
		{"exact.txt", bytes.Repeat([]byte("a"), ipc.FilePreviewMax), false, false, ipc.FilePreviewMax},
		{"long.txt", append(bytes.Repeat([]byte("a"), ipc.FilePreviewMax-1), []byte("中文")...), false, true, ipc.FilePreviewMax - 1},
		{"zero.bin", []byte{'x', 0}, true, false, 0},
		{"invalid.txt", []byte{'x', 0xff}, true, false, 0},
	} {
		if err := os.WriteFile(filepath.Join(dir, tc.name), tc.input, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := readFilePreview(root, tc.name)
		if err != nil || got.Binary != tc.binary || got.Truncated != tc.truncated ||
			got.Size != int64(len(tc.input)) || len(got.Data) != tc.length {
			t.Errorf("%s = %+v, %v", tc.name, gotSummary(got), err)
		}
	}
}

func gotSummary(preview ipc.FilePreview) ipc.FilePreview {
	preview.Data = nil
	return preview
}

func TestListDirHidesGitAndRejectsEscapes(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{".git", "nested"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	entries, err := listDirectory(t.Context(), root, ".", directoryOptions{})
	if err != nil || len(entries.Entries) != 2 || string(entries.Entries[0].Name) != "nested" || !entries.Entries[0].Dir {
		t.Fatalf("list = %+v, %v", entries, err)
	}
	if err := os.WriteFile(filepath.Join(other, "secret"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "escape")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := listDirectory(t.Context(), root, "escape", directoryOptions{}); err == nil {
		t.Error("listed an escaping symlink")
	}
	if _, err := readFilePreview(root, filepath.Join("escape", "secret")); err == nil {
		t.Error("read through an escaping symlink")
	}
}

func TestFileDirectoryNaturallySortsAndFiltersDots(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{".git", ".private", "folder10", "folder2"} {
		if err := root.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{".env", "a2", "a10", "a002"} {
		if err := root.WriteFile(name, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, hidden := range []bool{true, false} {
		result, err := listDirectory(t.Context(), root, ".", directoryOptions{hideDotfiles: hidden})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range result.Entries {
			names = append(names, string(entry.Name))
		}
		want := []string{"folder2", "folder10", "a002", "a2", "a10"}
		if !hidden {
			want = []string{".private", "folder2", "folder10", ".env", "a002", "a2", "a10"}
		}
		if !slices.Equal(names, want) {
			t.Fatalf("hideDotfiles=%v: got %v, want %v", hidden, names, want)
		}
	}
}
