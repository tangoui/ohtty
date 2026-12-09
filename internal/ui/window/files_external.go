package window

import (
	"path"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
)

func workspacePathWithin(name, directory string) bool {
	return name == directory || strings.HasPrefix(name, directory+"/")
}

func (w *Window) renameWorkspaceFiles(group *fileTabGroup, from, to string) {
	active := w.activeFileGroup() == group
	for _, tab := range slices.Clone(group.tabs) {
		if !workspacePathWithin(tab.path, from) {
			continue
		}
		name := to + strings.TrimPrefix(tab.path, from)
		conflict := slices.IndexFunc(group.tabs, func(other *fileTab) bool {
			return other != tab && other.path == name
		})
		if conflict >= 0 {
			other := group.tabs[conflict]
			if other.document.dirty() || other.document.saving {
				w.markWorkspaceFileMissing(group, tab)
				tab.document.problem = i18n.Text("fileWorkspace.pathAlreadyOpen")
				continue
			}
			w.removeWorkspaceFile(group, other)
		}
		if active && group.active == tab {
			w.inspection.stopActiveDocumentRead()
			w.inspection.files.selected = []string{name}
		}
		tab.path, tab.document.name = name, name
		tab.document.deleted = false
	}
	w.persistFileTabs(group)
	w.invalidate()
}

func (w *Window) markWorkspaceFileMissing(group *fileTabGroup, tab *fileTab) {
	if !tab.document.dirty() {
		w.removeWorkspaceFile(group, tab)
		return
	}
	d := &tab.document
	d.deleted, tab.fixed = true, true
	d.disk, d.diskImage = nil, nil
	d.problem, d.watchError = "", ""
	d.closeDiff()
	w.persistFileTabs(group)
	w.invalidate()
}

func (w *Window) saveWorkspaceTabAs(group *fileTabGroup, tab *fileTab, name string, done func()) bool {
	d := &tab.document
	if !d.deleted || !d.dirty() || d.saving {
		return false
	}
	if !validFileGitPath(name) || name == tab.path {
		d.problem = i18n.Text("fileWorkspace.saveAsInvalidPath")
		return false
	}
	if slices.ContainsFunc(group.tabs, func(other *fileTab) bool { return other.path == name }) {
		d.problem = i18n.Text("fileWorkspace.pathAlreadyOpen")
		return false
	}
	req := workspaceTabRequest(group, tab, "saveDocument")
	req.Inspect.Path, req.Inspect.DocumentCreate = []byte(name), true
	req.Inspect.DocumentData = []byte(d.text.Snapshot().TextWithEOL())
	if len(req.Inspect.DocumentData) > ipc.FileDocumentMax {
		d.problem = i18n.Text("fileWorkspace.saveTooLarge")
		return false
	}
	d.problem = ""
	version := d.text.Model.Buffer().AltVersion()
	if w.activeFileGroup() == group && group.active == tab {
		w.inspection.stopActiveDocumentRead()
	}
	d.saving = w.requestFileDocument(group, tab, "save", req, func(reply inspectionReply) {
		w.applyWorkspaceSaveAs(group, tab, name, version, reply)
		if done != nil {
			done()
		}
	})
	return d.saving
}

func (w *Window) applyWorkspaceSaveAs(group *fileTabGroup, tab *fileTab, name string, version uint64, reply inspectionReply) {
	w.applyWorkspaceSave(&tab.document, version, reply)
	if tab.document.problem != "" {
		return
	}
	tab.path, tab.document.name, tab.document.deleted = name, name, false
	if w.activeFileGroup() == group && group.active == tab {
		w.selectWorkspaceFileInTree(name)
		w.reloadFileDirectories()
		w.loadFileTreeDirectories()
	}
	w.persistFileTabs(group)
}

type workspaceSaveAsPrompt struct {
	group *fileTabGroup
	tab   *fileTab
	name  string
	open  bool
	done  func()
}

func (w *Window) openWorkspaceSaveAs(group *fileTabGroup, tab *fileTab, done func()) bool {
	if w.fileSaveAs != nil || !tab.document.deleted {
		return false
	}
	extension := path.Ext(tab.path)
	w.fileSaveAs = &workspaceSaveAsPrompt{
		group: group, tab: tab, name: strings.TrimSuffix(tab.path, extension) + "-copy" + extension,
		open: true, done: done,
	}
	w.invalidate()
	return true
}

func (w *Window) finishWorkspaceSaveAs(prompt *workspaceSaveAsPrompt) {
	if w.fileSaveAs != prompt {
		return
	}
	w.fileSaveAs = nil
	if prompt.done != nil {
		prompt.done()
	}
	w.invalidate()
}

func (w *Window) workspaceSaveAsDialog(c *ui.Context) {
	prompt := w.fileSaveAs
	if prompt == nil {
		return
	}
	if !prompt.open {
		w.finishWorkspaceSaveAs(prompt)
		return
	}
	d := &prompt.tab.document
	adaptiveModal(c, &prompt.open, i18n.Text("fileWorkspace.saveAs"), confirmWidth).
		MaskClosable(!d.saving).Keyboard(!d.saving).Closable(false).Footer(func() {
		if ui.Button(c, i18n.Text("fileWorkspace.cancel")).Disabled(d.saving).Clicked() {
			w.finishWorkspaceSaveAs(prompt)
		}
		if ui.Button(c, i18n.Text("fileWorkspace.save")).Primary().Disabled(d.saving).Clicked() {
			w.saveWorkspaceTabAs(prompt.group, prompt.tab, prompt.name, func() {
				if !d.deleted {
					w.finishWorkspaceSaveAs(prompt)
				}
			})
		}
	}).Body(func() {
		label := i18n.Text("fileWorkspace.saveAsPath")
		ui.Text(c, label)
		ui.Input(c, &prompt.name).A11yLabel(label).Disabled(d.saving)
		if d.problem != "" {
			ui.Text(c, d.problem).Secondary()
		}
	})
}
