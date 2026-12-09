package window

import (
	"image"
	"path/filepath"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/editor/diffview"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

const workspaceWatchInterval = 1200 * time.Millisecond

type workspaceDocument struct {
	deleted       bool
	preview       *ipc.FilePreview
	text          *editor.State
	image         image.Image
	imageScale    float32
	imageFitScale float32
	error         string
	markdown      bool
	previewLine   int
	loading       bool
	identity      string
	name          string
	savedVersion  uint64
	disk          *ipc.FilePreview
	diskImage     image.Image
	diff          *diffview.State
	diffOpen      bool
	saving        bool
	nextCheck     time.Time
	problem       string
	watchError    string
	leaveOpen     bool
	leave         func()
	find          workspaceFind
}

func (d *workspaceDocument) closeDiff() {
	if d.diff != nil {
		d.diff.Close()
		d.diff = nil
	}
	d.diffOpen = false
}

func (d *workspaceDocument) close() {
	d.closeDiff()
	if d.text != nil {
		d.text.Close()
	}
	*d = workspaceDocument{}
}

func (d *workspaceDocument) dirty() bool {
	return d.name != "" && d.text != nil && d.text.Model.Buffer().AltVersion() != d.savedVersion
}

func (d *workspaceDocument) writable() bool {
	return !d.deleted && d.preview != nil && d.name != "" && d.preview.ReadOnly == "" && !d.preview.Binary && d.preview.Special == ""
}

func (f *fileInspection) editorDirty() bool      { return f.doc().dirty() }
func (f *fileInspection) documentWritable() bool { return f.doc().writable() }

func (w *Window) workspaceDocumentRequest(op, name string) ipc.Control {
	f := &w.inspection.files
	return ipc.Control{Op: op, PaneID: f.source.pane, Inspect: ipc.InspectionRequest{
		Path: []byte(name), Root: f.root.Path, UseSessionDir: !f.source.follow, UsePinnedRoot: f.source.pinned,
	}}
}

func (f *fileInspection) applyWorkspaceDocument(file *ipc.FilePreview, previewImage image.Image) {
	f.doc().apply(file, previewImage)
}

func (d *workspaceDocument) apply(file *ipc.FilePreview, previewImage image.Image) {
	if d.text != nil {
		d.previewLine = d.text.Snapshot().LineOf(d.text.Primary().Head) + 1
		d.text.Close()
		d.text = nil
	}
	d.closeDiff()
	d.disk, d.diskImage = nil, nil
	d.savedVersion, d.problem, d.watchError = 0, "", ""
	d.find.changed = true
	d.preview, d.image = file, previewImage
}

func (w *Window) workspaceWatch(c *ui.Context) {
	f := &w.inspection.files
	d := f.doc()
	if d.name == "" || d.saving || f.doc().preview == nil || f.doc().preview.Revision == "" {
		return
	}
	now := c.Now()
	if d.nextCheck.IsZero() {
		d.nextCheck = now.Add(workspaceWatchInterval)
	}
	due := !now.Before(d.nextCheck)
	if due {
		d.nextCheck = now.Add(workspaceWatchInterval)
	}
	if due && w.inspection.requests["files:watch"] == nil {
		w.requestInspection("files:watch", w.workspaceDocumentRequest("openDocument", d.name), func(reply inspectionReply) {
			if reply.err != nil {
				d.watchError = i18n.Text("fileWorkspace.watchFailed", "error", reply.err)
				return
			}
			d.watchError = ""
			w.workspaceDiskChanged(reply.data.File, reply.image)
		})
	}
	c.WakeAt(d.nextCheck)
}

func (w *Window) workspaceDiskChanged(disk *ipc.FilePreview, previewImage image.Image) {
	w.applyWorkspaceDisk(w.inspection.files.doc(), disk, previewImage)
}

func (w *Window) applyWorkspaceDisk(d *workspaceDocument, disk *ipc.FilePreview, previewImage image.Image) {
	if disk == nil || d.preview == nil {
		return
	}
	if disk.Revision == d.preview.Revision {
		d.disk, d.diskImage = nil, nil
		d.closeDiff()
		return
	}
	if d.disk == nil || d.disk.Revision != disk.Revision {
		w.queueFileGitRefresh()
	}
	if !d.dirty() && !d.diffOpen {
		d.apply(disk, previewImage)
	} else if d.disk == nil || disk.Revision != d.disk.Revision {
		d.disk, d.diskImage = disk, previewImage
		d.closeDiff()
	}
}

func (w *Window) saveWorkspaceTab(group *fileTabGroup, tab *fileTab, done func()) bool {
	d := &tab.document
	if d.deleted && d.dirty() && !d.saving {
		return w.openWorkspaceSaveAs(group, tab, done)
	}
	if !d.dirty() || !d.writable() || d.saving || d.disk != nil {
		return false
	}
	request := workspaceTabRequest(group, tab, "saveDocument")
	request.Inspect.DocumentData = []byte(d.text.Snapshot().TextWithEOL())
	if len(request.Inspect.DocumentData) > ipc.FileDocumentMax {
		d.problem = i18n.Text("fileWorkspace.saveTooLarge")
		w.invalidate()
		return false
	}
	d.problem = ""
	request.Inspect.DocumentRevision = d.preview.Revision
	request.Inspect.DocumentIdentity = d.identity
	version := d.text.Model.Buffer().AltVersion()
	if w.activeFileGroup() == group && group.active == tab {
		w.inspection.stopActiveDocumentRead()
	}
	d.saving = w.requestFileDocument(group, tab, "save", request, func(reply inspectionReply) {
		if reply.err == nil && reply.data != nil && reply.data.DocumentStatus == "missing" {
			d.saving = false
			w.markWorkspaceFileMissing(group, tab)
		} else {
			w.applyWorkspaceSave(d, version, reply)
		}
		if done != nil {
			done()
		}
	})
	w.invalidate()
	return d.saving
}

func (w *Window) applyWorkspaceSave(d *workspaceDocument, version uint64, reply inspectionReply) {
	d.saving = false
	switch {
	case reply.err != nil:
		d.problem = i18n.Text("fileWorkspace.saveFailed", "error", reply.err)
	case reply.data == nil || reply.data.File == nil:
		d.problem = i18n.Text("fileWorkspace.saveFailed", "error", ipc.ErrProtocol)
	case reply.data.FileConflict:
		w.applyWorkspaceDisk(d, reply.data.File, reply.image)
	default:
		d.preview, d.savedVersion = reply.data.File, version
		d.identity = reply.data.DocumentIdentity
		w.queueFileGitRefresh()
	}
}

func (w *Window) saveWorkspaceEdit() {
	if group := w.activeFileGroup(); group != nil && group.active != nil {
		tab := group.active
		if !group.changingRoot {
			w.saveWorkspaceTab(group, tab, nil)
		}
		return
	}
	f := &w.inspection.files
	d := f.doc()
	if w.client == nil || !f.editorDirty() || d.saving || d.disk != nil || !f.documentWritable() {
		return
	}
	d.problem = ""
	request := w.workspaceDocumentRequest("saveDocument", d.name)
	request.Inspect.DocumentData = []byte(f.doc().text.Snapshot().TextWithEOL())
	if len(request.Inspect.DocumentData) > ipc.FileDocumentMax {
		d.problem = i18n.Text("fileWorkspace.saveTooLarge")
		w.invalidate()
		return
	}
	d.saving = true
	request.Inspect.DocumentRevision = f.doc().preview.Revision
	savedVersion := f.doc().text.Model.Buffer().AltVersion()
	w.inspection.cancelCalls("files:watch")
	w.requestInspection("files:save", request, func(reply inspectionReply) {
		d.saving = false
		if reply.err != nil {
			d.problem = i18n.Text("fileWorkspace.saveFailed", "error", reply.err)
			return
		}
		if reply.data.FileConflict {
			w.workspaceDiskChanged(reply.data.File, reply.image)
			return
		}
		f.doc().preview = reply.data.File
		d.savedVersion = savedVersion
		w.queueFileGitRefresh()
		if !f.editorDirty() {
			w.finishWorkspaceLeave()
		}
	})
	w.invalidate()
}

func (w *Window) confirmWorkspaceLeave(next func()) bool {
	f := &w.inspection.files
	d := f.doc()
	if !f.editorDirty() && !d.saving {
		return false
	}
	if d.leave == nil {
		d.leaveOpen, d.leave = true, next
		w.invalidate()
	}
	return true
}

func (w *Window) finishWorkspaceLeave() {
	d := w.inspection.files.doc()
	next := d.leave
	d.leaveOpen, d.leave = false, nil
	if next != nil {
		next()
	}
}

func (w *Window) legacyWorkspaceLeaveDialog(c *ui.Context) {
	f := &w.inspection.files
	d := f.doc()
	if !d.leaveOpen {
		d.leave = nil
		return
	}
	adaptiveModal(c, &d.leaveOpen, i18n.Text("fileWorkspace.unsavedTitle"), confirmWidth).
		MaskClosable(!d.saving).Keyboard(!d.saving).Closable(false).Footer(func() {
		if ui.Button(c, i18n.Text("fileWorkspace.cancel")).Disabled(d.saving).Clicked() {
			d.leaveOpen, d.leave = false, nil
		}
		if ui.Button(c, i18n.Text("fileWorkspace.discard")).Disabled(d.saving).Clicked() {
			f.applyWorkspaceDocument(f.doc().preview, f.doc().image)
			w.finishWorkspaceLeave()
		}
		if ui.Button(c, i18n.Text("fileWorkspace.save")).Primary().Disabled(d.saving || d.disk != nil).Clicked() {
			w.saveWorkspaceEdit()
		}
	}).Body(func() {
		ui.Text(c, i18n.Text("fileWorkspace.unsavedMessage", "name", inspectLabel(d.name)))
		if d.problem != "" {
			ui.Text(c, d.problem).Secondary()
		}
	})
}

func (w *Window) workspaceDocumentView(c *ui.Context) {
	f := &w.inspection.files
	d := f.doc()
	file := f.doc().preview
	// The editor is retained while viewing Markdown or a conflict.
	if !file.Binary && file.Special == "" && f.doc().text == nil {
		f.doc().text = editor.NewState(string(file.Data), d.name, inspectionEditorTheme(c))
		applyFileWordWrap(f.doc().text, !w.inspectionPreference().NoFileWrap)
		f.doc().text.Options.RenderLineHighlight = editor.RenderLineHighlightNone
		d.savedVersion = f.doc().text.Model.Buffer().AltVersion()
	}
	// Other documents opened in tabs keep their own state; follow the setting here.
	applyFileMinimap(d.text, !w.inspectionPreference().NoFileMinimap)
	if d.deleted {
		ui.Row(c, func() {
			ui.Text(c, i18n.Text("fileWorkspace.deleted"))
			if ui.Button(c, i18n.Text("fileWorkspace.saveAs")).Small().Disabled(d.saving).Clicked() {
				w.saveWorkspaceEdit()
			}
		}, layout.Gap(6), layout.Middle())
	}
	if file.ReadOnly != "" {
		showWorkspaceReadOnly(c, file)
	}
	if d.problem != "" {
		ui.Text(c, d.problem).Secondary()
	}
	if d.watchError != "" {
		ui.Text(c, d.watchError).Secondary()
	}
	if d.disk != nil {
		w.workspaceConflict(c)
		if f.doc().preview != file {
			c.Invalidate()
			return
		}
	}
	switch {
	case d.diffOpen && d.diff != nil:
		th := inspectionEditorTheme(c)
		d.diff.Original.Theme, d.diff.Modified.Theme = th, th
		diffview.View(c, d.diff).Labels(i18n.Text("fileWorkspace.onDisk"), i18n.Text("fileWorkspace.myEdits")).
			Layout(layout.Fill(), layout.MinH(0), layout.MinW(0))
	case file.Special != "", file.Binary:
		w.fileWorkspaceNonText(c, f)
	case f.doc().markdown:
		if link := ui.Markdown(c, f.doc().text.Snapshot().TextWithEOL(), layout.Fill(), layout.MinH(0)).Virtual().ClickedLink(); link != "" {
			w.openLink(link, false) // web links; relative document links are not resolved
		}
	default:
		f.doc().text.Theme = inspectionEditorTheme(c)
		if f.doc().previewLine > 0 {
			jumpWorkspaceLine(f.doc().text, f.doc().previewLine)
			f.doc().previewLine = 0
		}
		group := w.activeFileGroup()
		view := editor.View(c, f.doc().text).ReadOnly(!d.deleted && !f.documentWritable() || group != nil && group.changingRoot).Layout(layout.Fill(), layout.MinH(0), layout.MinW(0))
		view.Box().Semantics(a11y.RoleTextbox, i18n.Text("remote.filePreview"))
		w.workspaceFindWidget(c, view)
		if group := w.activeFileGroup(); group != nil && group.active != nil {
			wasFixed := group.active.fixed
			group.pinEdited(group.active)
			if !wasFixed && group.active.fixed {
				w.persistFileTabs(group)
			}
		}
		if view.Changed() {
			c.Invalidate()
		}
	}
}

func (w *Window) fileWorkspaceNonText(c *ui.Context, f *fileInspection) {
	switch {
	case f.doc().preview.Special != "":
		inspectionEmpty(c, specialFileLabel(f.doc().preview.Special))
	case f.doc().image != nil:
		fileImagePreview(c, f, inspectLabel(f.doc().name))
	default:
		// Binary content cannot be shown as text; the sniffed MIME type of its
		// first bytes (a bundle starts with text headers) would only mislead.
		ui.Column(c, func() {
			ui.Icon(c, lucide.FileX).Size(28).Color(c.Theme.TextQuaternary)
			ui.Text(c, i18n.Text("fileWorkspace.binaryUnpreviewable", "size", sftpSize(f.doc().preview.Size))).
				Size(c.Theme.FontSizeSM).Secondary()
			if f.root.Path != "" && f.doc().name != "" && w.manager != nil {
				if ui.Button(c, i18n.Text("remote.openWithDefaultApp")).Small().Clicked() {
					w.fileActionError(shell.OpenPath(w.manager.app, filepath.Join(f.root.Path, filepath.FromSlash(f.doc().name))))
				}
			} else {
				ui.Button(c, i18n.Text("remote.openWithDefaultApp")).Small().Disabled(true)
			}
		}, layout.Fill(), layout.MinH(0), layout.Center(), layout.Gap(8))
	}
}

func showWorkspaceReadOnly(c *ui.Context, file *ipc.FilePreview) {
	key := ""
	switch file.ReadOnly {
	case "size":
		key = "fileWorkspace.size"
		if file.Truncated && !file.Binary {
			key = "fileWorkspace.sizeTruncated"
		}
	case "permission", "link", "binary", "special":
		key = "fileWorkspace." + file.ReadOnly
	}
	if key != "" {
		// Shrink(0): squeezing the single ellipsized line let the next row overlap it.
		ui.Text(c, i18n.Text(key)).Secondary().Ellipsis().Layout(layout.Shrink(0), layout.MinW(0))
	}
}

func (w *Window) workspaceConflict(c *ui.Context) {
	f := &w.inspection.files
	d := f.doc()
	ui.Column(c, func() {
		ui.Text(c, i18n.Text("fileWorkspace.externalChange")).NoWrap().Ellipsis()
		ui.Row(c, func() {
			if ui.Button(c, i18n.Text("fileWorkspace.reloadDisk")).Small().Clicked() {
				f.applyWorkspaceDocument(d.disk, d.diskImage)
			}
			if ui.Button(c, i18n.Text("fileWorkspace.keepMine")).Small().Disabled(d.disk == nil || d.disk.ReadOnly != "").Clicked() {
				f.doc().preview = d.disk
				d.disk, d.diskImage = nil, nil
				d.closeDiff()
			}
			if ui.Button(c, i18n.Text("fileWorkspace.compare")).Small().
				Disabled(d.disk == nil || d.disk.Binary || d.disk.Truncated || d.disk.Special != "").Clicked() {
				if d.diffOpen {
					d.closeDiff()
					return
				}
				data := f.doc().text.Snapshot().TextWithEOL()
				d.diff = diffview.New(editor.NewModel(d.name, string(d.disk.Data), nil),
					editor.NewModel(d.name, data, nil), inspectionEditorTheme(c))
				d.diff.Modified.Options.ReadOnly = true
				d.diff.Options.RenderMarginRevertIcon = false
				d.diffOpen = true
			}
		}, layout.Gap(6))
	}, layout.Pad(8), layout.Gap(6)).Bg(c.Theme.FillSecondary).Radius(6)
}

func jumpWorkspaceLine(state *editor.State, line int) {
	snapshot := state.Snapshot()
	line = max(0, min(line-1, snapshot.LineCount()-1))
	offset := snapshot.LineStart(line)
	state.SetSelections([]editor.Selection{{Anchor: offset, Head: offset}})
	state.RevealLine(line, editor.RevealCenter)
}
