package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

type filesAIAttribution struct {
	root  string
	marks map[string]string
}

func filesAIRepoRoot(ctx context.Context, repo gitRepository) string {
	if !repo.exists {
		return ""
	}
	out, err := repo.run(ctx, nil, 64<<10, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	root, _ := filepath.EvalSymlinks(strings.TrimSuffix(string(out), "\n"))
	return root
}

func sampleFilesAIAttribution(ctx context.Context, round filesAIRound) filesAIAttribution {
	repo, err := openGit(ctx, round.CWD)
	if err != nil {
		return filesAIAttribution{}
	}
	dir := filesAIRepoRoot(ctx, repo)
	if dir == "" {
		return filesAIAttribution{}
	}
	repo.dir, repo.prefix = dir, ""
	status, err := repo.status(ctx)
	root, openErr := os.OpenRoot(dir)
	if openErr != nil {
		return filesAIAttribution{}
	}
	defer root.Close()
	out := filesAIAttribution{root: dir, marks: make(map[string]string)}
	for _, exact := range round.Exact {
		// Resolve the parent even for a file the Agent deleted.
		parent, err := filepath.EvalSymlinks(filepath.Dir(exact))
		if err != nil {
			continue
		}
		local, err := filepath.Rel(dir, filepath.Join(parent, filepath.Base(exact)))
		if err != nil || local == "." || !filepath.IsLocal(local) || !filesAIPathInWorktree(root, local) {
			continue
		}
		out.marks[filepath.ToSlash(local)] = "exact"
	}
	if err != nil {
		return out
	}
	exact := out.marks
	out.marks = make(map[string]string, len(exact))
	window := !round.Start.IsZero() && !round.End.Before(round.Start) && !filesAIHasOverlap(ctx, dir, round)
	for _, change := range status.Changes {
		name := string(change.Path)
		local := filepath.FromSlash(name)
		if change.Submodule != "" || name == "" || !filepath.IsLocal(local) || !filesAIPathInWorktree(root, local) {
			continue
		}
		if exact[name] != "" {
			out.marks[name] = "exact"
			continue
		}
		if !window {
			continue
		}
		info, err := root.Lstat(local)
		if err == nil && info.Mode().IsRegular() && !info.ModTime().Before(round.Start) && !info.ModTime().After(round.End) {
			out.marks[name] = "window"
		}
	}
	return out
}

func filesAIPathInWorktree(root *os.Root, local string) bool {
	if local == ".git" || strings.HasPrefix(filepath.ToSlash(local), ".git/") {
		return false
	}
	if info, err := root.Lstat(local); err == nil && !info.Mode().IsRegular() {
		return false
	}
	for dir := filepath.Dir(local); dir != "."; dir = filepath.Dir(dir) {
		if _, err := root.Lstat(filepath.Join(dir, ".git")); err == nil {
			return false
		}
	}
	_, err := root.Stat(filepath.Dir(local))
	return err == nil
}

func filesAIHasOverlap(ctx context.Context, root string, round filesAIRound) bool {
	checked := make(map[string]bool)
	for _, other := range round.Others {
		if other.SessionID == round.SessionID || !other.End.After(round.Start) ||
			!other.Start.IsZero() && !other.Start.Before(round.End) {
			continue
		}
		for _, dir := range other.Directories {
			if checked[dir] {
				continue
			}
			checked[dir] = true
			repo, err := openGit(ctx, dir)
			if err == nil && filesAIRepoRoot(ctx, repo) == root {
				return true
			}
		}
	}
	return false
}

func (d *Daemon) applyFilesAIAttributionLocked(round filesAIRound) bool {
	state := &d.filesAI.state
	repo := round.attribution.root
	if repo == "" || len(round.attribution.marks) == 0 {
		return false
	}
	marks := state.Repositories[repo]
	state.Sequence++
	changed := false
	for name, source := range round.attribution.marks {
		saved := d.filesAI.saves[repo][name]
		if !saved.IsZero() && (round.Start.IsZero() || !saved.Before(round.Start)) {
			continue
		}
		old := slices.IndexFunc(marks, func(mark store.FileAIMark) bool { return string(mark.Path) == name })
		if old >= 0 && (marks[old].At.After(round.End) || marks[old].Source == "user" &&
			(round.Start.IsZero() || !marks[old].At.Before(round.Start))) {
			continue
		}
		mark := store.FileAIMark{Path: []byte(name), Agent: round.Agent, SessionID: round.SessionID,
			At: round.End, Sequence: state.Sequence, Source: source}
		if old >= 0 {
			marks[old] = mark
		} else {
			marks = append(marks, mark)
		}
		changed = true
	}
	state.Repositories[repo] = marks
	state.TrimMarks()
	return changed
}

func (d *Daemon) recordFilesAIUserSave(ctx context.Context, root *os.Root, path string, at time.Time) {
	d.mu.Lock()
	on := d.filesAI.ctx != nil && d.state.Settings.FileAIMarksEnabled()
	d.mu.Unlock()
	if !on {
		return
	}
	repo, err := openGit(ctx, filepath.Join(root.Name(), filepath.Dir(path)))
	if err != nil {
		return
	}
	dir := filesAIRepoRoot(ctx, repo)
	if dir == "" {
		return
	}
	real, err := filepath.EvalSymlinks(filepath.Join(root.Name(), filepath.Dir(path)))
	if err != nil {
		return
	}
	local, err := filepath.Rel(dir, filepath.Join(real, filepath.Base(path)))
	if err != nil || !filepath.IsLocal(local) {
		return
	}
	name := filepath.ToSlash(local)
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.state.Settings.FileAIMarksEnabled() {
		return
	}
	if d.filesAI.saves[dir] == nil {
		d.filesAI.saves[dir] = make(map[string]time.Time)
	}
	d.filesAI.saves[dir][name] = at
	state := &d.filesAI.state
	state.Sequence++
	marks := state.Repositories[dir]
	marks = slices.DeleteFunc(marks, func(mark store.FileAIMark) bool { return string(mark.Path) == name })
	state.Repositories[dir] = append(marks, store.FileAIMark{Path: []byte(name), At: at, Sequence: state.Sequence, Source: "user"})
	state.TrimMarks()
	_ = d.store.SaveFilesAI(*state)
	d.refreshFilesAIRepoLocked(dir, "")
}

func (d *Daemon) reconcileFilesAIStatus(repoRoot, prefix string, status ipc.GitStatus, snapshot uint64) map[string]store.FileAIMark {
	d.mu.Lock()
	defer d.mu.Unlock()
	state := &d.filesAI.state
	marks := state.Repositories[repoRoot]
	if len(marks) == 0 || !status.Repository || !d.state.Settings.FileAIMarksEnabled() {
		return nil
	}
	changed := make(map[string]bool, len(status.Changes))
	for _, change := range status.Changes {
		if change.Submodule == "" {
			changed[string(change.Path)] = true
		}
	}
	out := make(map[string]store.FileAIMark)
	kept := slices.DeleteFunc(marks, func(mark store.FileAIMark) bool {
		path, covered := strings.CutPrefix(string(mark.Path), prefix)
		if !covered {
			return false
		}
		if changed[path] {
			out[path] = mark
			return false
		}
		return mark.Sequence <= snapshot
	})
	if len(kept) != len(marks) {
		if len(kept) == 0 {
			delete(state.Repositories, repoRoot)
		} else {
			state.Repositories[repoRoot] = kept
		}
		_ = d.store.SaveFilesAI(*state)
	}
	return out
}

func (d *Daemon) refreshFilesAIRepoLocked(root, origin string) {
	for _, session := range d.state.Sessions {
		if session.ID == origin || slices.ContainsFunc(session.Tabs, func(tab model.Tab) bool {
			if tab.Kind != model.FilesTab || tab.HostID != "" {
				return false
			}
			local, err := filepath.Rel(root, tab.Directory)
			return err == nil && filepath.IsLocal(local)
		}) {
			d.gitChangedLocked(session.ID)
		}
	}
}

func projectFilesAIStatus(status *ipc.GitStatus, marks map[string]store.FileAIMark) {
	for i := range status.Changes {
		change := &status.Changes[i]
		if mark, ok := marks[string(change.Path)]; ok {
			change.Attribution = &ipc.FileAttribution{Source: mark.Source, Agent: mark.Agent, At: mark.At}
		}
	}
}

func stripUnsupportedFilesAI(status *ipc.GitStatus, caps uint64) {
	const required = ipc.GitV1 | ipc.FilesWorkbenchV1 | ipc.FilesWorkbenchAIV1
	if caps&required != required {
		for i := range status.Changes {
			status.Changes[i].Attribution = nil
		}
	}
}
