package window

import (
	"image"
	"time"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/editor/diffview"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

const workspaceWatchInterval = 1200 * time.Millisecond

type workspaceDocument struct {
	name         string
	savedVersion uint64
	disk         *ipc.FilePreview
	diskImage    image.Image
	diff         *diffview.State
	diffOpen     bool
	saving       bool
	nextCheck    time.Time
	problem      string
	watchError   string
	leaveOpen    bool
	leave        func()
	find         workspaceFind
}

func (d *workspaceDocument) closeDiff() {
	if d.diff != nil {
		d.diff.Close()
		d.diff = nil
	}
	d.diffOpen = false
}

func (f *fileInspection) editorDirty() bool {
	return f.document.name != "" && f.text != nil && f.text.Model.Buffer().AltVersion() != f.document.savedVersion
}

func (f *fileInspection) documentWritable() bool {
	return f.preview != nil && f.document.name != "" && f.preview.ReadOnly == "" && !f.preview.Binary && f.preview.Special == ""
}

func (w *Window) workspaceDocumentRequest(op, name string) ipc.Control {
	f := &w.inspection.files
	return ipc.Control{Op: op, PaneID: f.source.pane, Inspect: ipc.InspectionRequest{
		Path: []byte(name), Root: f.root.Path, UseSessionDir: !f.source.follow, UsePinnedRoot: f.source.pinned,
	}}
}

func (f *fileInspection) applyWorkspaceDocument(file *ipc.FilePreview, previewImage image.Image) {
	if f.text != nil {
		f.previewLine = f.text.Snapshot().LineOf(f.text.Primary().Head) + 1
		f.text.Close()
		f.text = nil
	}
	d := &f.document
	d.closeDiff()
	d.disk, d.diskImage = nil, nil
	d.savedVersion, d.problem, d.watchError = 0, "", ""
	d.find.changed = true
	f.preview, f.image = file, previewImage
}

func (w *Window) workspaceWatch(c *ui.Context) {
	f := &w.inspection.files
	d := &f.document
	if d.name == "" || d.saving || f.preview == nil || f.preview.Revision == "" {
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
	f := &w.inspection.files
	d := &f.document
	if disk == nil {
		return
	}
	if disk.Revision == f.preview.Revision {
		d.disk, d.diskImage = nil, nil
		return
	}
	if !f.editorDirty() && !d.diffOpen {
		f.applyWorkspaceDocument(disk, previewImage)
	} else if d.disk == nil || disk.Revision != d.disk.Revision {
		d.disk, d.diskImage = disk, previewImage
		d.closeDiff()
	}
}

func (w *Window) saveWorkspaceEdit() {
	f := &w.inspection.files
	d := &f.document
	if w.client == nil || !f.editorDirty() || d.saving || d.disk != nil || !f.documentWritable() {
		return
	}
	d.problem = ""
	request := w.workspaceDocumentRequest("saveDocument", d.name)
	request.Inspect.DocumentData = []byte(f.text.Snapshot().TextWithEOL())
	if len(request.Inspect.DocumentData) > ipc.FileDocumentMax {
		d.problem = i18n.Text("fileWorkspace.saveTooLarge")
		w.invalidate()
		return
	}
	d.saving = true
	request.Inspect.DocumentRevision = f.preview.Revision
	savedVersion := f.text.Model.Buffer().AltVersion()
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
		f.preview = reply.data.File
		d.savedVersion = savedVersion
		if !f.editorDirty() {
			w.finishWorkspaceLeave()
		}
	})
	w.invalidate()
}

func (w *Window) confirmWorkspaceLeave(next func()) bool {
	f := &w.inspection.files
	d := &f.document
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
	d := &w.inspection.files.document
	next := d.leave
	d.leaveOpen, d.leave = false, nil
	if next != nil {
		next()
	}
}

func (w *Window) workspaceLeaveDialog(c *ui.Context) {
	f := &w.inspection.files
	d := &f.document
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
			f.applyWorkspaceDocument(f.preview, f.image)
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
	d := &f.document
	file := f.preview
	// The editor is retained while viewing Markdown or a conflict.
	if !file.Binary && file.Special == "" && f.text == nil {
		f.text = editor.NewState(string(file.Data), d.name, inspectionEditorTheme(c))
		f.text.Options.RenderLineHighlight = editor.RenderLineHighlightNone
		d.savedVersion = f.text.Model.Buffer().AltVersion()
	}
	ui.Row(c, func() {
		ui.Text(c, inspectLabel(d.name)).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		if f.editorDirty() {
			ui.Row(c, func() { ui.Text(c, "●").Color(c.Theme.Primary.Base) }).
				Semantics(a11y.RoleText, i18n.Text("fileWorkspace.unsaved"))
		}
		if d.saving {
			ui.Text(c, i18n.Text("fileWorkspace.saving")).Secondary().NoWrap()
		}
		if f.documentWritable() {
			toolButton(c, lucide.Save, i18n.Text("fileWorkspace.save"), !f.editorDirty() || d.saving || d.disk != nil, w.saveWorkspaceEdit)
		}
	}, layout.Middle(), layout.Gap(6))
	if file.ReadOnly != "" {
		showWorkspaceReadOnly(c, file.ReadOnly)
	}
	if d.problem != "" {
		ui.Text(c, d.problem).Secondary()
	}
	if d.watchError != "" {
		ui.Text(c, d.watchError).Secondary()
	}
	if d.disk != nil {
		w.workspaceConflict(c)
		if f.preview != file {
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
		fileWorkspaceNonText(c, f)
	case f.markdown:
		ui.Markdown(c, f.text.Snapshot().TextWithEOL(), layout.Fill(), layout.MinH(0)).Virtual()
	default:
		f.text.Theme = inspectionEditorTheme(c)
		if f.previewLine > 0 {
			jumpWorkspaceLine(f.text, f.previewLine)
			f.previewLine = 0
		}
		view := editor.View(c, f.text).ReadOnly(!f.documentWritable()).Layout(layout.Fill(), layout.MinH(0), layout.MinW(0))
		view.Box().Semantics(a11y.RoleTextbox, i18n.Text("remote.filePreview"))
		w.workspaceFindWidget(c, view)
		if view.Changed() {
			c.Invalidate()
		}
	}
}

func fileWorkspaceNonText(c *ui.Context, f *fileInspection) {
	switch {
	case f.preview.Special != "":
		inspectionEmpty(c, specialFileLabel(f.preview.Special))
	case f.image != nil:
		fileImagePreview(c, f, inspectLabel(f.document.name))
	default:
		inspectionEmpty(c, i18n.Text("fileWorkspace.binarySize", "mime", f.preview.MIME, "size", f.preview.Size))
	}
}

func showWorkspaceReadOnly(c *ui.Context, reason string) {
	switch reason {
	case "size", "permission", "link", "binary", "special":
		ui.Text(c, i18n.Text("fileWorkspace."+reason)).Secondary().Ellipsis()
	}
}

func (w *Window) workspaceConflict(c *ui.Context) {
	f := &w.inspection.files
	d := &f.document
	ui.Column(c, func() {
		ui.Text(c, i18n.Text("fileWorkspace.externalChange")).NoWrap().Ellipsis()
		ui.Row(c, func() {
			if ui.Button(c, i18n.Text("fileWorkspace.reloadDisk")).Small().Clicked() {
				f.applyWorkspaceDocument(d.disk, d.diskImage)
			}
			if ui.Button(c, i18n.Text("fileWorkspace.keepMine")).Small().Disabled(d.disk == nil || d.disk.ReadOnly != "").Clicked() {
				f.preview = d.disk
				d.disk, d.diskImage = nil, nil
				d.closeDiff()
			}
			if ui.Button(c, i18n.Text("fileWorkspace.compare")).Small().
				Disabled(d.disk == nil || d.disk.Binary || d.disk.Truncated || d.disk.Special != "").Clicked() {
				if d.diffOpen {
					d.closeDiff()
					return
				}
				data := f.text.Snapshot().TextWithEOL()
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
