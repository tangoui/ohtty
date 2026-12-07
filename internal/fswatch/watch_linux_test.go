package fswatch

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWatchLinuxSkipsNoiseDirs(t *testing.T) {
	for _, tt := range []struct {
		name  string
		dirs  []string
		opts  Options
		count int
	}{
		{"worktree", []string{"src/pkg", "src/node_modules/a/b", ".git/objects/xx", ".git/logs", ".git/refs"}, Options{}, 5},
		{"gitdir", []string{"objects/xx", "logs/refs", "refs/heads"}, Options{GitDir: true}, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for _, dir := range tt.dirs {
				makeWatchDir(t, filepath.Join(root, dir))
			}
			w, err := Watch(root, tt.opts, func(Batch) {})
			if err != nil {
				t.Fatal(err)
			}
			defer w.Stop()
			if got := watchCount(w); got != tt.count {
				t.Fatalf("registered %d watches, want %d", got, tt.count)
			}
		})
	}
}

func TestWatchLinuxLimit(t *testing.T) {
	root := t.TempDir()
	makeWatchDir(t, filepath.Join(root, "a/b/c/d"))
	before := inotifyFDs(t)
	w, err := Watch(root, Options{MaxWatches: 3}, func(Batch) {})
	if err == nil {
		w.Stop()
		t.Fatal("expected a watch limit error")
	}
	if after := inotifyFDs(t); before != after {
		t.Fatalf("inotify fd count changed from %d to %d", before, after)
	}
}

func TestWatchLinuxRuntimeLimit(t *testing.T) {
	root := t.TempDir()
	makeWatchDir(t, filepath.Join(root, "existing"))
	batches := make(chan Batch, 8)
	w, err := Watch(root, Options{MaxWatches: 2}, func(b Batch) { batches <- b })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	makeWatchDir(t, filepath.Join(root, "second"))
	waitBatch(t, batches, func(b Batch) bool { return b.Err != nil })
}

func TestWatchLinuxDirectoryMove(t *testing.T) {
	root := t.TempDir()
	makeWatchDir(t, filepath.Join(root, "before", "sub"))
	_, batches := startTestWatch(t, root)
	if err := os.Rename(filepath.Join(root, "before"), filepath.Join(root, "after")); err != nil {
		t.Fatal(err)
	}
	waitBatch(t, batches, func(b Batch) bool {
		return slices.Contains(b.Files, "before") && slices.Contains(b.Files, "after")
	})
	const rel = "after/sub/a.txt"
	writeWatchFile(t, filepath.Join(root, rel))
	waitBatch(t, batches, func(b Batch) bool { return slices.Contains(b.Files, rel) })
}

func TestWatchLinuxAncestorMove(t *testing.T) {
	base := t.TempDir()
	parent := filepath.Join(base, "before")
	root := filepath.Join(parent, "parent", "watch")
	makeWatchDir(t, root)
	_, batches := startTestWatch(t, root)
	if err := os.Rename(parent, filepath.Join(base, "after")); err != nil {
		t.Fatal(err)
	}
	waitBatch(t, batches, func(b Batch) bool { return b.Err != nil })
}

func inotifyFDs(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ent := range entries {
		if name, _ := os.Readlink(filepath.Join("/proc/self/fd", ent.Name())); name == "anon_inode:inotify" {
			n++
		}
	}
	return n
}
