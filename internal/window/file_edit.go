package window

import (
	"path"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

type fileClipboard struct{ root, relative string }

type fileInlineEdit struct {
	op, target, name, problem string
	focus, busy               bool
}

func (edit fileInlineEdit) newEntry() bool {
	return edit.op == "createFile" || edit.op == "createDirectory"
}

func (w *Window) writableFileTree() bool {
	return w.inspection.files.root.Path != "" && w.client != nil && w.client.Welcome.Capabilities&ipc.FileWritesV1 != 0
}

func (w *Window) beginFileEdit(op, target string) {
	f := &w.inspection.files
	if !w.writableFileTree() || f.edit.busy {
		return
	}
	f.edit = fileInlineEdit{op: op, target: target, focus: true}
	if op == "renameFile" {
		f.edit.name = path.Base(target)
	} else {
		f.treeFocus = fileEditPlaceholder
		if target != "." && !slices.Contains(f.expanded, target) {
			f.expanded = append(f.expanded, target)
			w.loadDirectory(target)
		}
	}
	f.fileRows = nil
	w.invalidate()
}

func (w *Window) fileNameEditor(c *ui.Context, depth int) {
	f := &w.inspection.files
	edit := &f.edit
	ui.Row(c, func() {
		field := ui.Input(c, &edit.name).Size(ui.Small).Placeholder(i18n.Text("remote.name")).A11yLabel(i18n.Text("remote.fileItemName")).
			Layout(layout.Fill(), layout.MinW(0))
		if edit.focus {
			field.Focus().SelectAll()
			edit.focus = false
		}
		if field.Changed() {
			edit.problem = ""
		}
		if edit.problem != "" {
			ui.Tooltip(c, edit.problem, func() {
				ui.Text(c, edit.problem).Size(c.Theme.FontSizeSM).Color(c.Theme.Error.Base).
					NoWrap().Ellipsis().Layout(layout.MinW(0), layout.MaxW(98))
			})
		}
		if edit.busy {
			return
		}
		if field.Focused() && c.Escape() {
			f.treeFocus = edit.target
			f.edit, f.fileRows = fileInlineEdit{}, nil
			c.Invalidate()
			return
		}
		if field.Submitted() {
			edit.busy = true
			w.writeFile(edit.op, edit.target, edit.name, "", func(message string) {
				edit.busy, edit.problem = false, message
			})
		}
	}, layout.Fill(), layout.MinW(0), layout.Middle(), layout.Gap(4),
		layout.Padding(geom.Insets{Left: float32(depth*14 + 4), Right: 4}))
}

func (w *Window) fileTreeShortcut(event input.KeyEvent, key string, directory bool) bool {
	primary := event.Mods.Shortcut()
	alt, shift := event.Mods.Has(input.ModAlt), event.Mods.Has(input.ModShift)
	switch {
	case event.Key == input.KeyC && primary && alt:
		if shift {
			w.fileContextAction("relative", key, nil)
		} else {
			w.fileContextAction("copy", key, nil)
		}
		return true
	case event.Key == input.KeyF && primary && shift && w.canSearchFiles():
		if !directory {
			key = path.Dir(key)
		}
		w.beginFileSearch(key)
		return true
	case event.Key == input.KeyEnter && !primary && !alt && !shift && w.writableFileTree():
		w.beginFileEdit("renameFile", key)
		return true
	case (event.Key == input.KeyBackspace || event.Key == input.KeyDelete) && primary && w.writableFileTree():
		w.askFileTrash(key)
		return true
	}
	return false
}

func (w *Window) askFileTrash(key string) {
	if !w.writableFileTree() {
		return
	}
	f := &w.inspection.files
	f.trash, f.trashOpen = key, true
	w.invalidate()
}

func (w *Window) confirmFileTrash(c *ui.Context) {
	f := &w.inspection.files
	dialog := adaptiveModal(c, &f.trashOpen, i18n.Text("remote.confirmMoveToTrash"), confirmWidth).OkText(i18n.Text("remote.moveToTrash")).CancelText(i18n.Text("sidebar.cancel")).Danger()
	scrollModalBody(c, dialog, true, func() { ui.Text(c, inspectLabel(path.Base(f.trash))).NoWrap().Ellipsis() })
	if dialog.Ok() {
		f.trashOpen = false
		c.Invalidate()
		w.writeFile("trashFile", f.trash, "", "", w.reportProblem)
	}
}

func (w *Window) writeFile(op, target, name, from string, onError func(string)) {
	f := &w.inspection.files
	if w.inspection.requests["files:write"] != nil {
		onError(i18n.Text("remote.anotherFileOperation"))
		return
	}
	apply := func() { w.writeFileNow(op, target, name, from, onError) }
	if !w.confirmWorkspaceLeave(apply) {
		apply()
	} else {
		f.edit.busy = false
	}
}

func (w *Window) writeFileNow(op, target, name, from string, onError func(string)) {
	f := &w.inspection.files
	f.edit.busy = f.edit.op != ""
	w.requestInspection("files:write", ipc.Control{Op: op, PaneID: f.source.pane, Inspect: ipc.InspectionRequest{
		Path: []byte(target), Name: []byte(name), Previous: []byte(from), Root: f.root.Path,
		UseSessionDir: !f.source.follow, UsePinnedRoot: f.source.pinned,
	}}, func(reply inspectionReply) {
		if reply.err != nil {
			onError(reply.err.Error())
			return
		}
		if reply.data == nil || reply.data.Path == nil {
			onError(i18n.Text("remote.missingFilePath"))
			return
		}
		w.refreshEditedFiles(op, target, *reply.data.Path)
	})
}

func (w *Window) refreshEditedFiles(op, target string, result ipc.ResolvedFilePath) {
	v := &w.inspection
	f := &v.files
	v.cancelCalls("files:dir:")
	v.cancelCalls("files:preview")
	f.edit, f.tree, f.fileRows = fileInlineEdit{}, nil, nil
	f.directories = make(map[string]*ipc.Directory)
	f.directoryErrors = make(map[string]string)
	pathNow := string(result.Relative)
	for i, dir := range f.expanded {
		if op == "renameFile" && (dir == target || strings.HasPrefix(dir, target+"/")) {
			f.expanded[i] = pathNow + strings.TrimPrefix(dir, target)
		}
	}
	if op == "trashFile" {
		f.expanded = slices.DeleteFunc(f.expanded, func(dir string) bool { return dir == target || strings.HasPrefix(dir, target+"/") })
		pathNow = path.Dir(target)
	}
	f.selected = []string{pathNow}
	f.treeFocus = pathNow
	pref := w.inspectionPreference()
	pref.File, pref.FileRoot = nil, ""
	if !result.Directory && op != "trashFile" {
		pref.File, pref.FileRoot = []byte(pathNow), f.root.Path
	}
	w.saveInspectionPreference(pref)
	f.closePreview()
	w.loadDirectory(".")
	for _, dir := range f.expanded {
		w.loadDirectory(dir)
	}
	w.invalidate()
}
