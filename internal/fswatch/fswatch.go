// Package fswatch delivers coalesced changes from a local directory tree.
package fswatch

import (
	"errors"
	"path/filepath"
	"time"
)

var ErrUnsupported = errors.New("fswatch: unsupported platform")

type Options struct {
	Delay      time.Duration // Defaults to 300 ms.
	MaxDirs    int           // Defaults to 512 per batch.
	MaxFiles   int           // Defaults to 2048 per batch.
	MaxWatches int           // Defaults to 8192 per root on Linux.
	GitDir     bool          // The root is a Git metadata directory.
}

type Batch struct {
	Dirs      []string // Parents of changed paths, including "." for the root.
	Files     []string // Changed paths. Both lists are root-relative, slash-separated and sorted.
	Worktree  bool     // A change outside Git metadata and noise paths.
	GitMeta   bool     // A change to Git metadata, excluding noise paths.
	Overflow  bool     // Some paths may be missing from this batch.
	NoiseOnly bool     // All events are known noise, even if path limits were exceeded.
	Err       error    // Terminal watcher failure.
}

type Stopper interface{ Stop() }

// Watch watches root recursively. onChange runs off the caller's thread and
// should return promptly. When finished, call Stop to release the watcher.
func Watch(root string, opts Options, onChange func(Batch)) (Stopper, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	opts = opts.withDefaults()
	c := newCoalescer(opts, func(delay time.Duration, run func()) stopTimer {
		return time.AfterFunc(delay, run)
	}, onChange)
	return watch(canonical, opts, c)
}

func (opts Options) withDefaults() Options {
	if opts.Delay <= 0 {
		opts.Delay = 300 * time.Millisecond
	}
	if opts.MaxDirs <= 0 {
		opts.MaxDirs = 512
	}
	if opts.MaxFiles <= 0 {
		opts.MaxFiles = 2048
	}
	if opts.MaxWatches <= 0 {
		opts.MaxWatches = 8192
	}
	return opts
}
