package window

import (
	"path"
	"path/filepath"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
)

type fileGitMark struct {
	code        string
	attribution *ipc.FileAttribution
	selection   gitSelection
}

type fileGitIndex struct {
	repository bool
	recentAI   []string
	files      map[string]fileGitMark
	ancestors  map[string]struct{}
}

func validFileGitPath(name string) bool {
	return name != "." && filepath.IsLocal(filepath.FromSlash(name)) && path.Clean(name) == name
}

func indexFileGitStatus(status *ipc.GitStatus) fileGitIndex {
	if status == nil || !status.Repository {
		return fileGitIndex{}
	}
	index := fileGitIndex{repository: true, files: make(map[string]fileGitMark, len(status.Changes)), ancestors: make(map[string]struct{})}
	for _, change := range status.Changes {
		name := string(change.Path)
		if change.Submodule != "" || !validFileGitPath(name) {
			continue
		}
		code, kind := change.Worktree, ipc.WorktreeDiff
		switch {
		case change.Index == "U" || change.Worktree == "U":
			code = "U"
		case change.Worktree == "?":
			kind = ipc.UntrackedDiff
		case change.Worktree == "":
			code, kind = change.Index, ipc.StagedDiff
		}
		if !validFileGitPath(string(change.Previous)) {
			change.Previous = nil
		}
		selection := makeGitFileRow(change, code, kind, "").selection
		switch code {
		case "?":
			code = "A"
		case "T":
			code = "M"
		case "C":
			code = "R"
		case "M", "A", "D", "R", "U":
		default:
			continue
		}
		index.files[name] = fileGitMark{code: code, selection: selection, attribution: change.Attribution}
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if _, seen := index.ancestors[dir]; seen {
				break
			}
			index.ancestors[dir] = struct{}{}
		}
	}
	index.buildRecentAI()
	return index
}

type fileGitState struct {
	index   fileGitIndex
	limited bool
	due     time.Time
}

func (s *fileGitState) schedule(now time.Time) {
	if s.due.IsZero() {
		s.due = now.Add(gitRefreshDelay)
	}
}

func (s *fileGitState) take(now time.Time, busy bool) bool {
	if busy || s.due.IsZero() || now.Before(s.due) {
		return false
	}
	s.due = time.Time{}
	return true
}

func (s *fileGitState) apply(reply inspectionReply) {
	s.index, s.limited = fileGitIndex{}, false
	if reply.err != nil {
		s.limited = reply.err.Error() == "Git output limit exceeded"
	} else if reply.data != nil {
		s.index = indexFileGitStatus(reply.data.Status)
	}
}

func (w *Window) hasFileWorkbenchGit() bool {
	const supported = ipc.GitV1 | ipc.FilesWorkbenchV1
	return w.client != nil && w.client.Welcome.Capabilities&supported == supported && !w.isRemoteInspectionTab()
}

func (w *Window) queueFileGitRefresh() {
	f := &w.inspection.files
	if w.inspection.page == filesPage && f.root.Path != "" && w.hasFileWorkbenchGit() {
		f.git.schedule(time.Now())
		w.invalidate()
	}
}

func (w *Window) fileGitRefresh(c *ui.Context) {
	const key = "files:git-status"
	v := &w.inspection
	f := &v.files
	root, tab, remote, generation := f.root.Path, v.tab, w.client, w.filesAIGeneration
	if f.git.due.IsZero() || v.requests[key] != nil || v.page != filesPage || root == "" || !w.hasFileWorkbenchGit() {
		return
	}
	if !f.git.take(c.Now(), false) {
		c.WakeAt(f.git.due)
		return
	}
	request := ipc.Control{Op: "gitStatus", TabID: v.tab, Inspect: ipc.InspectionRequest{Root: root}}
	w.requestInspection(key, request, func(reply inspectionReply) {
		if v.page == filesPage && f.root.Path == root && v.tab == tab && w.client == remote {
			if !w.hasFileWorkbenchAI() || !w.state.Settings.FileAIMarksEnabled() || w.filesAIGeneration != generation {
				if reply.data != nil && reply.data.Status != nil {
					for i := range reply.data.Status.Changes {
						reply.data.Status.Changes[i].Attribution = nil
					}
				}
			}
			f.applyGitStatus(reply)
			if !f.changesOnlyAvailable() {
				w.setFilesChangesOnly(false)
			}
		}
	})
}

func fileGitSelectionAtRoot(fileRoot, gitRoot string, selection gitSelection) (gitSelection, bool) {
	if !filepath.IsAbs(fileRoot) || !filepath.IsAbs(gitRoot) {
		return gitSelection{}, false
	}
	prefix, err := filepath.Rel(gitRoot, fileRoot)
	if err != nil || !filepath.IsLocal(prefix) || !validFileGitPath(string(selection.Path)) {
		return gitSelection{}, false
	}
	selection.Path = []byte(path.Join(filepath.ToSlash(prefix), string(selection.Path)))
	if len(selection.Previous) != 0 {
		if !validFileGitPath(string(selection.Previous)) {
			return gitSelection{}, false
		}
		selection.Previous = []byte(path.Join(filepath.ToSlash(prefix), string(selection.Previous)))
	}
	return selection, true
}

func fileGitTabRequest(root string) ipc.Control {
	return ipc.Control{Op: "openInspectionTab", TabKind: model.GitTab,
		Inspect: ipc.InspectionRequest{Path: []byte("."), Root: root}}
}

func (w *Window) canOpenFileGitChange(key string) bool {
	return w.hasFileWorkbenchGit() && w.client.Welcome.Capabilities&ipc.TypedTabsV1 != 0 &&
		w.inspection.files.git.index.files[key].code != ""
}

func (w *Window) openFileGitChange(key string) {
	if !w.canOpenFileGitChange(key) || w.activeFileGroup() == nil && w.confirmWorkspaceLeave(func() { w.openFileGitChange(key) }) {
		return
	}
	v := &w.inspection
	root := v.files.root.Path
	mark := v.files.git.index.files[key]
	w.requestInspection("files:git-tab", fileGitTabRequest(root), func(reply inspectionReply) {
		if v.files.root.Path != root {
			return
		}
		if reply.err != nil {
			w.reportProblem(reply.err.Error())
			return
		}
		sel, ok := fileGitSelectionAtRoot(root, reply.data.Root.Path, mark.selection)
		if !ok {
			w.reportProblem(i18n.Text("backend.fileOutsideRepository"))
			return
		}
		if v.prefs == nil {
			v.prefs = make(map[string]inspectionPreference)
		}
		pref := v.prefs[reply.tabID]
		pref.Git, pref.GitChanges = sel, sel
		v.prefs[reply.tabID] = pref
		w.persistSidebar()
		if reply.state != nil {
			w.update(*reply.state)
		}
		w.activateTabLocally(reply.tabID)
		if w.view.tab != reply.tabID {
			return
		}
		session := w.state.Session(w.view.session)
		w.syncInspection(session, session.Tab(reply.tabID))
		v.git.workbench.revealRow = gitRowKey(sel)
	})
}
