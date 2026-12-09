package window

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/fswatch"
	"github.com/tangoui/tango/ui"
)

const (
	fsWatchLinger = 750 * time.Millisecond
	fsWatchPoll   = 3 * time.Second
	fsWatchRetry  = time.Minute
)

type fsWatchKind uint8

const (
	fsWatchGit fsWatchKind = 1 << iota
	fsWatchGitDir
	fsWatchFiles
)

type fsWatchTarget struct {
	root string
	kind fsWatchKind
}

type fsWatchRoot struct {
	stop                       func()
	idleUntil, pollAt, retryAt time.Time
	generation                 uint64
	gitDir                     bool
	catchUp                    bool
}

func (r *fsWatchRoot) release() {
	r.generation++
	r.catchUp = false
	if r.stop != nil {
		r.stop()
		r.stop = nil
	}
}

type fsWatchManager struct {
	start                      func(string, fswatch.Options, func(fswatch.Batch)) (fswatch.Stopper, error)
	roots                      map[string]*fsWatchRoot
	seenFocus, focused         bool
	gitPath, gitDir, commonDir string
}

func (m *fsWatchManager) stop() {
	for _, root := range m.roots {
		root.release()
	}
	clear(m.roots)
	m.focused = false
	m.gitPath = ""
}

func (w *Window) fsWatchTargets() []fsWatchTarget {
	v := &w.inspection
	if w.client == nil || w.settingsOpen || w.state.Session(w.view.session) == nil ||
		v.session != w.view.session || v.tab != w.view.tab ||
		w.isRemoteInspectionTab() || w.surface != nil && windowHidden(w.surface) {
		return nil
	}
	switch v.page {
	case gitPage:
		if v.git.status == nil || !v.git.status.Repository || !filepath.IsAbs(v.git.root.Path) {
			return nil
		}
		root := filepath.Clean(v.git.root.Path)
		m := &w.fsWatch
		if m.gitPath != root {
			m.gitPath = root
			m.gitDir, m.commonDir = gitDirFor(root)
		}
		targets := []fsWatchTarget{{root, fsWatchGit}}
		if m.gitDir != "" {
			targets = append(targets, fsWatchTarget{m.gitDir, fsWatchGitDir})
		}
		if m.commonDir != "" && m.commonDir != m.gitDir {
			targets = append(targets, fsWatchTarget{m.commonDir, fsWatchGitDir})
		}
		return targets
	case filesPage:
		if !v.files.source.remote && filepath.IsAbs(v.files.root.Path) {
			return []fsWatchTarget{{filepath.Clean(v.files.root.Path), fsWatchFiles}}
		}
	}
	return nil
}

func (w *Window) syncFSWatch(c *ui.Context) {
	m := &w.fsWatch
	now := c.Now()
	focused := c.WindowFocused() && !w.settingsOpen && (w.surface == nil || !windowHidden(w.surface))
	regained := focused && m.seenFocus && !m.focused
	m.seenFocus, m.focused = true, focused

	wanted := make(map[string]fsWatchKind)
	for _, target := range w.fsWatchTargets() {
		wanted[target.root] |= target.kind
	}
	var all fsWatchKind
	for path, root := range m.roots {
		if wanted[path] != 0 {
			root.idleUntil = time.Time{}
			continue
		}
		if root.idleUntil.IsZero() {
			root.idleUntil = now.Add(fsWatchLinger)
		}
		if now.Before(root.idleUntil) {
			c.WakeAt(root.idleUntil)
		} else {
			root.release()
			delete(m.roots, path)
		}
	}
	var refresh fsWatchKind
	for path, kind := range wanted {
		all |= kind
		root := m.roots[path]
		if root == nil {
			root = &fsWatchRoot{}
			if m.roots == nil {
				m.roots = make(map[string]*fsWatchRoot)
			}
			m.roots[path] = root
			w.startFSWatch(fsWatchTarget{path, kind}, root, now)
		} else if root.gitDir != (kind&fsWatchGitDir != 0) {
			w.startFSWatch(fsWatchTarget{path, kind}, root, now)
		}
		if root.catchUp {
			refresh |= kind
			root.catchUp = false
		}
		if root.retryAt.IsZero() {
			continue
		}
		if focused && (regained || !now.Before(root.pollAt)) {
			refresh |= kind
			root.pollAt = now.Add(fsWatchPoll)
		}
		if !now.Before(root.retryAt) {
			w.startFSWatch(fsWatchTarget{path, kind}, root, now)
		}
		if !root.retryAt.IsZero() {
			c.WakeAt(root.retryAt)
			if focused {
				c.WakeAt(root.pollAt)
			}
		}
	}
	if regained {
		refresh |= all
	}
	if refresh != 0 {
		w.refreshWatchedAll(refresh, now)
	}
	if all&(fsWatchGit|fsWatchGitDir) != 0 {
		w.flushWatchedGit(c)
	} else {
		w.inspection.git.watch.clearPending()
	}
}

func (w *Window) startFSWatch(target fsWatchTarget, root *fsWatchRoot, now time.Time) {
	root.release()
	root.pollAt, root.retryAt = time.Time{}, time.Time{}
	gen := root.generation
	receive := func(batch fswatch.Batch) {
		w.post(func() {
			if w.fsWatch.roots[target.root] == root && root.generation == gen {
				w.applyFSBatch(target, batch, time.Now())
			}
		})
	}
	opts := fswatch.Options{GitDir: target.kind&fsWatchGitDir != 0}
	root.gitDir = opts.GitDir
	if start := w.fsWatch.start; start != nil {
		s, err := start(target.root, opts, receive)
		if err != nil {
			w.failFSWatch(target.root, root, err, now)
		} else {
			root.stop = s.Stop
		}
		return
	}

	// Linux registers the directory tree before Watch returns.
	ctx, cancel := context.WithCancel(w.ctx)
	root.stop = cancel
	go func() {
		if ctx.Err() != nil {
			return
		}
		s, err := fswatch.Watch(target.root, opts, receive)
		if err != nil {
			receive(fswatch.Batch{Err: err})
			return
		}
		context.AfterFunc(ctx, s.Stop)
		w.post(func() { w.fsWatchReady(target.root, root, gen) })
	}()
}

func (w *Window) fsWatchReady(path string, root *fsWatchRoot, generation uint64) {
	if w.fsWatch.roots[path] == root && root.generation == generation {
		// The initial page snapshot predates native registration.
		root.catchUp = true
	}
}

func (w *Window) failFSWatch(path string, root *fsWatchRoot, err error, now time.Time) {
	slog.Debug("local file watch failed", "path", path, "error", err)
	root.release()
	root.pollAt, root.retryAt = now.Add(fsWatchPoll), now.Add(fsWatchRetry)
}

func (w *Window) applyFSBatch(target fsWatchTarget, b fswatch.Batch, now time.Time) {
	root := w.fsWatch.roots[target.root]
	if root == nil {
		return
	}
	if b.Err != nil {
		w.failFSWatch(target.root, root, b.Err, now)
		return
	}
	var kind fsWatchKind
	for _, current := range w.fsWatchTargets() {
		if current.root == target.root {
			kind |= current.kind
		}
	}
	if kind == 0 {
		return
	}
	if kind&(fsWatchGit|fsWatchGitDir) != 0 && !b.NoiseOnly && (b.Worktree || b.GitMeta || b.Overflow) {
		meta := b.GitMeta || b.Overflow || kind&fsWatchGitDir != 0
		w.inspection.git.watch.request(now, meta, b.Files)
		if kind&fsWatchGit != 0 && (b.Overflow || slices.Contains(b.Files, ".git")) {
			w.fsWatch.gitPath = ""
		}
	}
	if kind&fsWatchGitDir != 0 && slices.Contains(b.Files, "commondir") {
		w.fsWatch.gitPath = ""
	}
	if kind&fsWatchFiles != 0 {
		w.refreshWatchedFiles(b, now)
	}
}

func (w *Window) updateWatchGitVersions(versions map[string]uint64, now time.Time) {
	v := &w.inspection
	if v.page != gitPage || v.timer != nil || len(w.fsWatchTargets()) == 0 {
		w.updateGitVersions(versions)
		return
	}
	v.versionMap = versions
	version := versions[v.session]
	if version <= v.updates.version {
		return
	}
	v.updates.version = version
	watch := &v.git.watch
	idle := watch.dueAt().IsZero()
	watch.request(now, true, nil)
	if idle {
		// Give the native coalescer time to deliver the matching disk events.
		watch.due = maxTime(watch.due, now.Add(300*time.Millisecond+gitRefreshDelay))
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (w *Window) refreshWatchedAll(kind fsWatchKind, now time.Time) {
	if kind&(fsWatchGit|fsWatchGitDir) != 0 {
		watch := &w.inspection.git.watch
		watch.request(now, true, nil)
		watch.due = now
	}
	if kind&fsWatchFiles != 0 {
		w.refreshWatchedFiles(fswatch.Batch{Overflow: true}, now)
	}
}

func (w *Window) flushWatchedGit(c *ui.Context) {
	v := &w.inspection
	busy := v.requests["git:status"] != nil || v.timer != nil
	run, meta, changed := v.git.watch.take(c.Now(), busy)
	if run {
		if meta {
			w.refreshGit(false)
			w.refreshGitTabs(w.state.Session(w.view.session), true)
		} else {
			w.refreshGitStatus(changed)
		}
	}
	if due := v.git.watch.dueAt(); !due.IsZero() && !busy {
		c.WakeAt(due)
	}
}

func (w *Window) refreshWatchedFiles(b fswatch.Batch, now time.Time) {
	f := &w.inspection.files
	changesOnly := f.showingOnlyChanges()
	if !b.NoiseOnly && (changesOnly || b.Worktree || b.GitMeta || b.Overflow) {
		w.queueFileGitRefresh()
	}
	paths := fileWatchPaths(b.Files)
	if !changesOnly {
		dirs := fileWatchPaths(b.Dirs)
		for dir, loaded := range f.directories {
			if loaded != nil && (b.Overflow || dirs[dir] || gitWatchedPathChanged(paths, dir)) {
				w.requestFileDirectory(dir, true)
			}
		}
	}

	matches := func(name string) bool {
		return b.Overflow || gitWatchedPathChanged(paths, name)
	}
	if group := w.activeFileGroup(); group != nil {
		for _, tab := range group.tabs {
			if matches(tab.path) {
				tab.document.nextCheck = now
				if tab == group.active {
					w.checkFileTab(group, tab)
					if tab.document.loading {
						tab.document.nextCheck = now.Add(workspaceWatchInterval)
					}
				}
			}
		}
	} else if d := f.doc(); d.name != "" && matches(d.name) {
		d.nextCheck = now
	}
}

func fileWatchPaths(files []string) map[string]bool {
	paths := make(map[string]bool, len(files))
	for _, name := range files {
		paths[name] = true
	}
	return paths
}

func gitDirFor(worktree string) (gitDir, commonDir string) {
	pointer := readGitPath(filepath.Join(worktree, ".git"))
	rel, ok := strings.CutPrefix(pointer, "gitdir:")
	if !ok || strings.TrimSpace(rel) == "" {
		return "", ""
	}
	gitDir = resolveGitPath(worktree, strings.TrimSpace(rel))
	if common := readGitPath(filepath.Join(gitDir, "commondir")); common != "" {
		commonDir = resolveGitPath(gitDir, common)
	}
	return gitDir, commonDir
}

func readGitPath(name string) string {
	const maxPathFile = 64 * 1024
	info, err := os.Stat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPathFile {
		return ""
	}
	f, err := os.Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPathFile+1))
	if err != nil || len(data) > maxPathFile {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func resolveGitPath(base, name string) string {
	if !filepath.IsAbs(name) {
		name = filepath.Join(base, name)
	}
	return filepath.Clean(name)
}
