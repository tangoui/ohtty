package window

import (
	"path"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

const activeDocumentRead = "files:docread:"

func (g *fileTabGroup) checkDue(now time.Time, check func(*fileTab)) time.Time {
	tab := g.active
	if tab == nil {
		return time.Time{}
	}
	d := &tab.document
	if d.nextCheck.IsZero() {
		d.nextCheck = now.Add(workspaceWatchInterval)
	}
	if !now.Before(d.nextCheck) {
		d.nextCheck = now.Add(workspaceWatchInterval)
		if !d.loading && !d.saving {
			check(tab)
		}
	}
	return d.nextCheck
}

func (w *Window) loadActiveFileTab(group *fileTabGroup, now time.Time) {
	if w.activeFileGroup() != group || group.active == nil {
		return
	}
	tab := group.active
	tab.document.nextCheck = now.Add(workspaceWatchInterval)
	w.checkFileTab(group, tab)
}

func (w *Window) checkActiveFileTab(group *fileTabGroup, now time.Time) time.Time {
	if w.activeFileGroup() != group {
		return time.Time{}
	}
	return group.checkDue(now, func(tab *fileTab) { w.checkFileTab(group, tab) })
}

func (w *Window) checkFileTab(group *fileTabGroup, tab *fileTab) {
	d := &tab.document
	if d.loading || d.saving || group.changingRoot || w.inspection.requests[fileGroupWriteKey(group)] != nil {
		return
	}
	d.name = tab.path
	req := workspaceTabRequest(group, tab, "openDocument")
	req.Inspect.DocumentIdentity = d.identity
	if d.preview != nil && !d.deleted {
		req.Inspect.DocumentRevision = d.preview.Revision
	}
	for name, mark := range w.inspection.files.git.index.files {
		if mark.code == "R" && string(mark.selection.Previous) == tab.path {
			req.Inspect.DocumentCandidate = []byte(name)
			break
		}
	}
	d.loading = w.requestFileDocument(group, tab, "read", req, func(reply inspectionReply) {
		d.loading = false
		w.applyFileDocumentReply(group, tab, reply)
	})
}

func (w *Window) applyFileDocumentReply(group *fileTabGroup, tab *fileTab, reply inspectionReply) {
	d := &tab.document
	if reply.err != nil {
		if d.preview == nil {
			d.error = reply.err.Error()
		} else {
			d.watchError = i18n.Text("fileWorkspace.watchFailed", "error", reply.err)
		}
		return
	}
	d.error, d.watchError = "", ""
	switch reply.data.DocumentStatus {
	case "missing":
		if !d.deleted && w.activeFileGroup() == group {
			w.requestFileDirectory(path.Dir(tab.path), true)
			w.queueFileGitRefresh()
		}
		w.markWorkspaceFileMissing(group, tab)
		return
	case "renamed":
		if reply.data.Path == nil || !validFileGitPath(string(reply.data.Path.Relative)) {
			return
		}
		w.renameWorkspaceFiles(group, tab.path, string(reply.data.Path.Relative))
	}
	if d.deleted || !group.contains(tab) || reply.data.File == nil {
		return
	}
	d.identity = reply.data.DocumentIdentity
	if d.preview == nil {
		d.preview, d.image = reply.data.File, reply.image
	} else {
		w.applyWorkspaceDisk(d, reply.data.File, reply.image)
	}
}

func (v *inspectionView) stopActiveDocumentRead() {
	v.cancelCalls(activeDocumentRead)
	if d := v.files.activeDocument; d != nil {
		d.loading = false
	}
}
