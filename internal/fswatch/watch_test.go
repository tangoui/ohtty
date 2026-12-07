package fswatch

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func startTestWatch(t *testing.T, root string) (Stopper, <-chan Batch) {
	t.Helper()
	batches := make(chan Batch, 32)
	s, err := Watch(root, Options{}, func(b Batch) { batches <- b })
	if errors.Is(err, ErrUnsupported) {
		switch runtime.GOOS {
		case "darwin", "windows", "linux":
			t.Fatalf("native watcher unavailable: %v", err)
		default:
			t.Skip(err)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s, batches
}

func waitBatch(t *testing.T, batches <-chan Batch, match func(Batch) bool) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	var all Batch
	for {
		select {
		case b := <-batches:
			all.Dirs = append(all.Dirs, b.Dirs...)
			all.Files = append(all.Files, b.Files...)
			all.Worktree = all.Worktree || b.Worktree
			all.GitMeta = all.GitMeta || b.GitMeta
			all.Overflow = all.Overflow || b.Overflow
			all.Err = b.Err
			if match(all) {
				return
			}
			if b.Err != nil {
				t.Fatalf("watch failed: %v", b.Err)
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for change; received %+v", all)
		}
	}
}

func writeWatchFile(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(name, []byte("contents"), 0600); err != nil {
		t.Fatal(err)
	}
}

func makeWatchDir(t *testing.T, name string) {
	t.Helper()
	if err := os.MkdirAll(name, 0700); err != nil {
		t.Fatal(err)
	}
}

func TestWatchCreateModifyRemove(t *testing.T) {
	root := t.TempDir()
	const rel = "sub/中文 目录/a.txt"
	p := filepath.Join(root, rel)
	makeWatchDir(t, filepath.Dir(p))
	_, batches := startTestWatch(t, root)
	check := func(b Batch) bool {
		return b.Worktree && slices.Contains(b.Files, rel) && slices.Contains(b.Dirs, "sub/中文 目录")
	}
	writeWatchFile(t, p)
	waitBatch(t, batches, check)
	if err := os.WriteFile(p, []byte("longer new contents"), 0600); err != nil {
		t.Fatal(err)
	}
	waitBatch(t, batches, check)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	waitBatch(t, batches, check)
}

func TestWatchDirectoryCreatedAfterStart(t *testing.T) {
	root := t.TempDir()
	_, batches := startTestWatch(t, root)
	const rel = "new/deep/er/x.txt"
	p := filepath.Join(root, rel)
	makeWatchDir(t, filepath.Dir(p))
	writeWatchFile(t, p)
	waitBatch(t, batches, func(b Batch) bool { return slices.Contains(b.Files, rel) })
}

func TestWatchRename(t *testing.T) {
	root := t.TempDir()
	writeWatchFile(t, filepath.Join(root, "a.txt"))
	_, batches := startTestWatch(t, root)
	if err := os.Rename(filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	waitBatch(t, batches, func(b Batch) bool {
		return slices.Contains(b.Files, "a.txt") && slices.Contains(b.Files, "b.txt")
	})
}

func TestWatchGitMeta(t *testing.T) {
	root := t.TempDir()
	makeWatchDir(t, filepath.Join(root, ".git"))
	_, batches := startTestWatch(t, root)
	writeWatchFile(t, filepath.Join(root, ".git", "HEAD"))
	waitBatch(t, batches, func(b Batch) bool {
		return b.GitMeta && slices.Contains(b.Files, ".git/HEAD")
	})
}

func TestWatchStop(t *testing.T) {
	root := t.TempDir()
	s, batches := startTestWatch(t, root)
	s.Stop()
	s.Stop()
	writeWatchFile(t, filepath.Join(root, "after-stop.txt"))
	select {
	case b := <-batches:
		t.Fatalf("unexpected batch after Stop: %+v", b)
	case <-time.After(time.Second):
	}
}

func TestWatchRootRemoved(t *testing.T) {
	root := t.TempDir()
	_, batches := startTestWatch(t, root)
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	waitBatch(t, batches, func(b Batch) bool { return b.Err != nil })
}

func TestWatchRootRenamed(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	makeWatchDir(t, root)
	_, batches := startTestWatch(t, root)
	if err := os.Rename(root, filepath.Join(base, "moved")); err != nil {
		t.Fatal(err)
	}
	waitBatch(t, batches, func(b Batch) bool { return b.Err != nil })
}

func TestWatchStopFromErrorCallback(t *testing.T) {
	root := t.TempDir()
	stopped := make(chan struct{})
	stopper := make(chan Stopper, 1)
	w, err := Watch(root, Options{}, func(b Batch) {
		if b.Err != nil {
			(<-stopper).Stop()
			close(stopped)
		}
	})
	if errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	stopper <- w
	if err := os.RemoveAll(root); err != nil {
		w.Stop()
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return inside the terminal callback")
	}
}
