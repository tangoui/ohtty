package fswatch

import (
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

type rawEvent struct {
	rel      string
	overflow bool
	err      error
}

type stopTimer interface{ Stop() bool }

type coalescer struct {
	opts  Options
	after func(time.Duration, func()) stopTimer
	emit  func(Batch)

	deliver sync.Mutex // Keeps the final error behind any batch already being delivered.
	mu      sync.Mutex
	stopped bool
	timer   stopTimer
	limit   stopTimer
	serial  uint64
	epoch   uint64
	dirs    map[string]struct{}
	files   map[string]struct{}
	batch   Batch
	lost    bool
}

func newCoalescer(opts Options, after func(time.Duration, func()) stopTimer, emit func(Batch)) *coalescer {
	return &coalescer{
		opts: opts.withDefaults(), after: after, emit: emit,
		dirs: make(map[string]struct{}), files: make(map[string]struct{}),
	}
}

func classify(rel string) (noise, gitMeta bool) {
	if noisePath(rel) || gitNoisePath(strings.TrimPrefix(rel, ".git/")) && strings.HasPrefix(rel, ".git/") {
		return true, false
	}
	return false, rel == ".git" || strings.HasPrefix(rel, ".git/")
}

func noisePath(rel string) bool {
	base := path.Base(rel)
	return base == ".DS_Store" || strings.HasSuffix(base, ".lock") || slices.Contains(strings.Split(rel, "/"), "node_modules")
}

func gitNoisePath(rel string) bool {
	return rel == "objects" || rel == "logs" || strings.HasPrefix(rel, "objects/") || strings.HasPrefix(rel, "logs/")
}

func (c *coalescer) add(ev rawEvent) {
	if ev.err != nil {
		c.deliver.Lock()
		defer c.deliver.Unlock()
		if c.stopPending() {
			c.emit(Batch{Err: ev.err})
		}
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped || ev.rel == "" && !ev.overflow {
		return
	}
	if ev.rel != "" {
		noise, meta := classify(ev.rel)
		if c.opts.GitDir {
			noise, meta = noisePath(ev.rel) || gitNoisePath(ev.rel), true
		}
		c.batch.GitMeta = c.batch.GitMeta || !noise && meta
		c.batch.Worktree = c.batch.Worktree || !noise && !meta
		if !keepPath(c.dirs, path.Dir(ev.rel), c.opts.MaxDirs) {
			c.batch.Overflow = true
		}
		if !keepPath(c.files, ev.rel, c.opts.MaxFiles) {
			c.batch.Overflow = true
		}
	}
	c.batch.Overflow = c.batch.Overflow || ev.overflow
	c.lost = c.lost || ev.overflow
	if c.timer != nil {
		c.timer.Stop()
	} else {
		c.epoch++
		epoch := c.epoch
		c.limit = c.after(max(time.Second, c.opts.Delay), func() { c.flush(epoch, 0) })
	}
	c.serial++
	epoch, serial := c.epoch, c.serial
	c.timer = c.after(c.opts.Delay, func() { c.flush(epoch, serial) })
}

func keepPath(set map[string]struct{}, p string, max int) bool {
	if len(set) == max {
		_, alreadyKept := set[p]
		return alreadyKept
	}
	set[p] = struct{}{}
	return true
}

func (c *coalescer) flush(epoch, serial uint64) {
	c.deliver.Lock()
	defer c.deliver.Unlock()
	c.mu.Lock()
	if c.stopped || c.timer == nil || c.epoch != epoch || serial != 0 && c.serial != serial {
		c.mu.Unlock()
		return
	}
	b := c.batch
	b.NoiseOnly = !c.lost && !b.Worktree && !b.GitMeta
	b.Dirs = slices.Sorted(maps.Keys(c.dirs))
	b.Files = slices.Sorted(maps.Keys(c.files))
	clear(c.dirs)
	clear(c.files)
	c.batch, c.lost = Batch{}, false
	c.stopTimers()
	c.mu.Unlock()
	c.emit(b)
}

func (c *coalescer) stop() { c.stopPending() }

func (c *coalescer) stopPending() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return false
	}
	c.stopped = true
	c.stopTimers()
	c.dirs, c.files = nil, nil
	return true
}

func (c *coalescer) stopTimers() {
	if c.timer != nil {
		c.timer.Stop()
		c.limit.Stop()
		c.timer, c.limit = nil, nil
	}
}
