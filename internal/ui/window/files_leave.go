package window

import (
	"path/filepath"
	"slices"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
)

type workspaceLeaveTarget struct {
	group *fileTabGroup
	tab   *fileTab
}

type fileLeavePrompt struct {
	targets []workspaceLeaveTarget
	apply   func(bool)
	open    bool
	single  bool
	saving  bool
}

func (w *Window) workspaceLeaveTargets(owners []filePageKey) []workspaceLeaveTarget {
	var targets []workspaceLeaveTarget
	for owner, group := range w.inspection.fileGroups {
		if owners == nil || slices.Contains(owners, owner) {
			for _, tab := range group.tabs {
				if tab.document.dirty() || tab.document.saving {
					targets = append(targets, workspaceLeaveTarget{group, tab})
				}
			}
		}
	}
	slices.SortStableFunc(targets, func(a, b workspaceLeaveTarget) int {
		if a.group.owner.tab < b.group.owner.tab {
			return -1
		}
		if a.group.owner.tab > b.group.owner.tab {
			return 1
		}
		return 0
	})
	return targets
}

func (w *Window) confirmFileLeave(targets []workspaceLeaveTarget, single bool, apply func(bool)) bool {
	if w.fileLeave != nil {
		return true
	}
	if len(targets) == 0 {
		return false
	}
	w.fileLeave = &fileLeavePrompt{targets: targets, apply: apply, open: true, single: single}
	w.invalidate()
	return true
}

func (w *Window) finishFileLeave(prompt *fileLeavePrompt, discard bool) {
	if w.fileLeave == prompt {
		w.fileLeave = nil
		prompt.apply(discard)
	}
}

func (w *Window) saveFileLeave(prompt *fileLeavePrompt, send func(*fileTabGroup, *fileTab, func()) bool) {
	for _, target := range prompt.targets {
		d := &target.tab.document
		if !d.dirty() {
			continue
		}
		prompt.saving = true
		if !send(target.group, target.tab, func() {
			prompt.saving = false
			if w.fileLeave == prompt && !d.dirty() {
				w.saveFileLeave(prompt, send)
			}
			w.invalidate()
		}) {
			prompt.saving = false
		}
		return
	}
	w.finishFileLeave(prompt, false)
}

func (w *Window) workspaceLeaveDialog(c *ui.Context) {
	prompt := w.fileLeave
	if prompt == nil {
		w.legacyWorkspaceLeaveDialog(c)
		return
	}
	if !prompt.open {
		w.fileLeave = nil
		return
	}
	busy := prompt.saving || slices.ContainsFunc(prompt.targets, func(target workspaceLeaveTarget) bool {
		return target.tab.document.saving
	})
	save, discard := "fileWorkspace.saveAll", "fileWorkspace.discardAll"
	if prompt.single {
		save, discard = "fileWorkspace.save", "fileWorkspace.discard"
	}
	modal := adaptiveModal(c, &prompt.open, i18n.Text("fileWorkspace.unsavedTitle"), confirmWidth).
		MaskClosable(!busy).Keyboard(!busy).Closable(false).Footer(func() {
		if ui.Button(c, i18n.Text("fileWorkspace.cancel")).Disabled(busy).Clicked() {
			prompt.open = false
			w.invalidate()
		}
		if ui.Button(c, i18n.Text(discard)).Disabled(busy).Clicked() {
			w.finishFileLeave(prompt, true)
		}
		if ui.Button(c, i18n.Text(save)).Primary().Disabled(busy).Clicked() {
			w.saveFileLeave(prompt, w.saveWorkspaceTab)
		}
	})
	scrollModalBody(c, modal, true, func() {
		for _, target := range prompt.targets {
			d := &target.tab.document
			name := inspectLabel(target.tab.path)
			if prompt.single {
				name = i18n.Text("fileWorkspace.unsavedMessage", "name", name)
			}
			ui.Text(c, name)
			if !prompt.single {
				ui.Text(c, inspectLabel(homePath(w.home, target.group.root))).Secondary().Ellipsis()
			}
			if d.problem != "" {
				ui.Text(c, d.problem).Secondary()
			} else if d.disk != nil {
				ui.Text(c, i18n.Text("fileWorkspace.externalChange")).Secondary()
			}
		}
	})
}

func discardFileDrafts(targets []workspaceLeaveTarget) {
	for _, target := range targets {
		d := &target.tab.document
		if d.dirty() {
			d.apply(d.preview, d.image)
		}
	}
}

func (w *Window) confirmFileReload(next func()) {
	group := w.activeFileGroup()
	if group == nil {
		if !w.confirmWorkspaceLeave(next) {
			next()
		}
		return
	}
	targets := w.workspaceLeaveTargets([]filePageKey{group.owner})
	apply := func(discard bool) {
		if w.activeFileGroup() != group {
			return
		}
		if discard {
			discardFileDrafts(targets)
		}
		next()
	}
	if !w.confirmFileLeave(targets, false, apply) {
		apply(false)
	}
}

func filePathInRoot(oldRoot, name, newRoot string) (string, bool) {
	relative, err := filepath.Rel(newRoot, filepath.Join(oldRoot, filepath.FromSlash(name)))
	path := filepath.ToSlash(relative)
	return path, err == nil && validFileGitPath(path)
}

func (w *Window) changeFileRoot(relative string) {
	group := w.activeFileGroup()
	if group == nil || group.changingRoot || w.inspection.requests[fileGroupWriteKey(group)] != nil {
		return
	}
	owner, oldRoot := group.owner, group.root
	req := ipc.Control{Op: "resolveFilePath", SessionID: owner.session, TabID: owner.tab,
		Inspect: ipc.InspectionRequest{Path: []byte(relative), Root: oldRoot, UseSessionDir: true}}
	w.requestInspection("files:resolve-root", req, func(reply inspectionReply) {
		if reply.err != nil {
			w.reportProblem(reply.err.Error())
			return
		}
		if reply.data.Path == nil || !reply.data.Path.Directory || w.activeFileGroup() != group {
			return
		}
		newRoot := string(reply.data.Path.Absolute)
		if newRoot == oldRoot {
			return
		}
		targets := w.workspaceLeaveTargets([]filePageKey{owner})
		apply := func(discard bool) {
			w.pinWorkspaceRoot(group, req, newRoot, targets, discard)
		}
		if !w.confirmFileLeave(targets, false, apply) {
			apply(false)
		}
	})
}

func (w *Window) pinWorkspaceRoot(group *fileTabGroup, req ipc.Control, newRoot string, targets []workspaceLeaveTarget, discard bool) {
	req.Op = "pinFileRoot"
	oldRoot := group.root
	group.changingRoot = w.requestInspectionScoped("files:pin-root:"+group.owner.tab, req, nil, func() bool {
		return w.inspection.fileGroups[group.owner] == group && group.root == oldRoot
	}, func(reply inspectionReply) {
		group.changingRoot = false
		if reply.err != nil {
			w.reportProblem(reply.err.Error())
			return
		}
		if reply.data.Path == nil || string(reply.data.Path.Absolute) != newRoot || reply.state == nil {
			w.reportProblem(i18n.Text("remote.missingFilePath"))
			return
		}
		if discard {
			discardFileDrafts(targets)
		}
		if w.inspection.files.activeDocument != nil && w.view.tab == group.owner.tab {
			w.inspection.stopActiveDocumentRead()
		}
		for _, tab := range slices.Clone(group.tabs) {
			if name, ok := filePathInRoot(oldRoot, tab.path, newRoot); ok {
				tab.path, tab.document.name = name, name
			} else {
				group.remove(tab)
			}
		}
		group.root = newRoot
		w.persistFileTabs(group)
		w.update(*reply.state)
	})
}

func (w *Window) closeFileWindow(next func()) bool {
	targets := w.workspaceLeaveTargets(nil)
	if w.confirmFileLeave(targets, false, func(discard bool) {
		if discard {
			discardFileDrafts(targets)
		}
		next()
	}) {
		return true
	}
	return w.confirmWorkspaceLeave(next)
}

func (w *Window) quitWithFileDrafts() {
	windows := slices.Clone(w.manager.windows)
	var next func()
	next = func() {
		for len(windows) > 0 {
			window := windows[0]
			windows = windows[1:]
			if window.closeFileWindow(next) {
				return
			}
		}
		w.manager.app.Quit()
	}
	next()
}
