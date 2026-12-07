package fswatch

import (
	"errors"
	"slices"
	"testing"
	"time"
)

type manualTimer struct {
	run     func()
	stopped bool
	delay   time.Duration
}

func (mt *manualTimer) Stop() bool {
	wasActive := !mt.stopped
	mt.stopped = true
	return wasActive
}

type coalesceFixture struct {
	timers  []*manualTimer
	batches []Batch
}

func (f *coalesceFixture) new(opts Options) *coalescer {
	return newCoalescer(opts, func(delay time.Duration, run func()) stopTimer {
		mt := &manualTimer{run: run, delay: delay}
		f.timers = append(f.timers, mt)
		return mt
	}, func(b Batch) { f.batches = append(f.batches, b) })
}

func (f *coalesceFixture) fire() { f.timers[len(f.timers)-1].run() }

func TestClassify(t *testing.T) {
	for _, tt := range []struct {
		path           string
		noise, gitMeta bool
	}{
		{"src/a.go", false, false},
		{".git/HEAD", false, true},
		{".git/refs/heads/main", false, true},
		{".git/index", false, true},
		{".git/objects/ab/cd", true, false},
		{".git/logs/HEAD", true, false},
		{".git/index.lock", true, false},
		{"web/node_modules/x/y.js", true, false},
		{"a/.DS_Store", true, false},
		{"中文 目录/文件.txt", false, false},
	} {
		if noise, gitMeta := classify(tt.path); noise != tt.noise || gitMeta != tt.gitMeta {
			t.Errorf("classify(%q) = %t, %t, want %t, %t", tt.path, noise, gitMeta, tt.noise, tt.gitMeta)
		}
	}
}

func TestCoalesceMergesWithinDelay(t *testing.T) {
	var f coalesceFixture
	c := f.new(Options{})
	for _, file := range []string{"a/c.txt", "d.txt", "a/b.txt", "a/b.txt"} {
		c.add(rawEvent{rel: file})
	}
	if len(f.batches) != 0 {
		t.Fatal("emitted before timer fired")
	}
	f.fire()
	if len(f.batches) != 1 {
		t.Fatalf("batches = %v, want one batch", f.batches)
	}
	b := f.batches[0]
	if !slices.Equal(b.Dirs, []string{".", "a"}) || !slices.Equal(b.Files, []string{"a/b.txt", "a/c.txt", "d.txt"}) || !b.Worktree || b.GitMeta || b.Overflow {
		t.Fatalf("unexpected batch: %+v", b)
	}
}

func TestCoalesceTrailing(t *testing.T) {
	var f coalesceFixture
	c := f.new(Options{})
	c.add(rawEvent{rel: "a.txt"})
	c.add(rawEvent{rel: "b.txt"})
	// A timer that was already running can still call back after Stop.
	f.timers[len(f.timers)-2].run()
	if len(f.batches) != 0 {
		t.Fatal("superseded timer emitted a batch")
	}
	f.fire()
	c.add(rawEvent{rel: "c.txt"})
	f.fire()
	if len(f.batches) != 2 || !slices.Equal(f.batches[1].Files, []string{"c.txt"}) {
		t.Fatalf("unexpected batches: %+v", f.batches)
	}
}

func TestCoalesceFlushesDuringContinuousWrites(t *testing.T) {
	var f coalesceFixture
	c := f.new(Options{})
	for _, name := range []string{"first", "second", "third", "fourth"} {
		c.add(rawEvent{rel: name})
	}
	for _, timer := range f.timers {
		if !timer.stopped && timer.delay == time.Second {
			timer.run()
		}
	}
	if len(f.batches) != 1 || len(f.batches[0].Files) != 4 {
		t.Fatalf("continuous writes did not flush within a second: %+v", f.batches)
	}
	f.fire()
	if len(f.batches) != 1 {
		t.Fatal("superseded trailing timer emitted again")
	}
}

func TestCoalesceNoiseOverflow(t *testing.T) {
	var f coalesceFixture
	c := f.new(Options{MaxFiles: 1})
	c.add(rawEvent{rel: "node_modules/a"})
	c.add(rawEvent{rel: "node_modules/b"})
	f.fire()
	if b := f.batches[0]; !b.Overflow || !b.NoiseOnly {
		t.Fatalf("expected overflow from known noise: %+v", b)
	}
	c.add(rawEvent{rel: "node_modules/c"})
	c.add(rawEvent{overflow: true})
	f.fire()
	if b := f.batches[1]; !b.Overflow || b.NoiseOnly {
		t.Fatalf("kernel overflow cannot be classified as noise: %+v", b)
	}
}

func TestCoalesceNoiseOnly(t *testing.T) {
	var f coalesceFixture
	c := f.new(Options{})
	c.add(rawEvent{rel: "node_modules/x.js"})
	f.fire()
	b := f.batches[0]
	if !slices.Equal(b.Files, []string{"node_modules/x.js"}) || !slices.Equal(b.Dirs, []string{"node_modules"}) || b.Worktree || b.GitMeta {
		t.Fatalf("unexpected batch: %+v", b)
	}
}

func TestCoalesceGitMeta(t *testing.T) {
	var f coalesceFixture
	c := f.new(Options{})
	c.add(rawEvent{rel: ".git/HEAD"})
	f.fire()
	if b := f.batches[0]; !b.GitMeta || b.Worktree {
		t.Fatalf("unexpected batch: %+v", b)
	}
}

func TestCoalesceGitDirOption(t *testing.T) {
	var f coalesceFixture
	c := f.new(Options{GitDir: true})
	c.add(rawEvent{rel: "objects/ab/cd"})
	f.fire()
	if b := f.batches[0]; b.GitMeta || b.Worktree {
		t.Fatalf("Git object should be noise in a separate gitdir: %+v", b)
	}
	c.add(rawEvent{rel: "refs/heads/x"})
	f.fire()
	if b := f.batches[1]; !b.GitMeta || b.Worktree {
		t.Fatalf("unexpected batch: %+v", b)
	}
}

func TestCoalesceCaps(t *testing.T) {
	var f coalesceFixture
	c := f.new(Options{MaxDirs: 2, MaxFiles: 3})
	for _, file := range []string{"a/x", "b/x", "c/x", "d/x", "e/x"} {
		c.add(rawEvent{rel: file})
	}
	f.fire()
	if b := f.batches[0]; len(f.batches) != 1 || !b.Overflow || len(b.Dirs) > 2 || len(b.Files) > 3 {
		t.Fatalf("unexpected batches: %+v", f.batches)
	}
}

func TestCoalesceOverflowAndErr(t *testing.T) {
	var f coalesceFixture
	c := f.new(Options{})
	c.add(rawEvent{overflow: true})
	f.fire()
	if !f.batches[0].Overflow {
		t.Fatalf("unexpected batch: %+v", f.batches[0])
	}
	c.add(rawEvent{rel: "a.txt"})
	err := errors.New("root disappeared")
	c.add(rawEvent{err: err})
	if len(f.batches) != 2 || f.batches[1].Err != err {
		t.Fatalf("expected immediate error batch, got %+v", f.batches)
	}
	c.add(rawEvent{rel: "b.txt"})
	f.fire()
	if len(f.batches) != 2 {
		t.Fatalf("emitted after terminal error: %+v", f.batches)
	}
}
