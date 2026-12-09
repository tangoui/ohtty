package window

import (
	"runtime"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

func (w *Window) fileEditorHeader(c *ui.Context, name string) {
	f := &w.inspection.files
	label := inspectLabel(name)
	crumbs := strings.ReplaceAll(label, "/", " › ")
	ui.Row(c, func() {
		ui.Tooltip(c, label, func() {
			ui.Text(c, crumbs).Size(c.Theme.FontSizeSM).Weight(text.Medium).
				NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		})
		if w.canOpenFileGitChange(name) && ui.Button(c, i18n.Text("fileWorkspace.viewChanges")).Small().
			Layout(layout.Shrink(0)).Clicked() {
			w.openFileGitChange(name)
		}
		const terminalCaps = ipc.FileActionsV1 | ipc.TypedTabsV1
		if name != "" && w.client != nil && w.client.Welcome.Capabilities&terminalCaps == terminalCaps && !w.isRemoteInspectionTab() {
			if ui.Button(c, i18n.Text("fileWorkspace.openInTerminal")).Small().Layout(layout.Shrink(0)).Clicked() {
				open := func() { w.fileContextAction("terminal-tab", name, nil) }
				if w.activeFileGroup() != nil || !w.confirmWorkspaceLeave(open) {
					open()
				}
			}
		}
		if f.documentWritable() {
			toolButton(c, lucide.Save, i18n.Text("fileWorkspace.save"),
				!f.editorDirty() || f.doc().saving || f.doc().disk != nil, w.saveWorkspaceEdit)
		}
	}, layout.Middle(), layout.MinW(0), layout.Gap(6))
}

func applyFileWordWrap(state *editor.State, enabled bool) {
	if state == nil {
		return
	}
	mode := editor.WrapOff
	if enabled {
		mode = editor.WrapOn
	}
	state.Options.WordWrap = mode
	if !state.LargeFile() && state.WordWrap() != mode {
		state.ToggleWordWrap()
	}
}

func applyFileMinimap(state *editor.State, enabled bool) {
	if state != nil {
		state.Options.Minimap.Enabled = enabled
	}
}

func fileEditorPosition(state *editor.State) (line, column int) {
	snapshot := state.Snapshot()
	pos := snapshot.PosOf(state.Primary().Head)
	return pos.Line + 1, snapshot.UTF16Col(pos.Line, pos.Col) + 1
}

func fileEditorLanguage(id string) string {
	switch id {
	case "", "plaintext":
		return i18n.Text("fileWorkspace.plainText")
	case "go":
		return "Go"
	case "javascript":
		return "JavaScript"
	case "typescript":
		return "TypeScript"
	case "json":
		return "JSON"
	case "yaml":
		return "YAML"
	case "markdown":
		return "Markdown"
	default:
		return id
	}
}

func (w *Window) fileEditorStatus(c *ui.Context, name string) {
	f := &w.inspection.files
	ui.Div(c, layout.H(1), layout.Shrink(0)).Bg(c.Theme.BorderSecondary)
	ui.Row(c, func() {
		if f.doc().text != nil && f.doc().image == nil && !f.doc().preview.Binary && f.doc().preview.Special == "" {
			fileStatusText(c, fileEditorLanguage(f.doc().text.Model.Language())).Secondary()
			if !f.doc().markdown && !f.doc().diffOpen {
				line, column := fileEditorPosition(f.doc().text)
				fileStatusText(c, i18n.Text("fileWorkspace.cursorPosition", "line", line, "column", column)).Secondary()
			}
		}
		if mark := f.git.index.files[name]; f.doc().deleted {
			fileStatusText(c, i18n.Text("fileWorkspace.deleted")).Color(c.Theme.Warning.Text)
		} else if mark.code != "" {
			fileStatusText(c, i18n.Text("fileWorkspace.git"+mark.code)).Color(gitStatusColor(c.Theme, mark.code))
		}
		if attribution := f.git.index.files[name].attribution; attribution != nil {
			now := c.Now()
			if label := fileAIStatusText(attribution, now); label != "" {
				fileStatusText(c, label).Secondary()
				if isAIFileMark(attribution) {
					elapsed := max(0, now.Sub(attribution.At))
					c.WakeAt(now.Add(time.Minute - elapsed%time.Minute))
				}
			}
		}
		ui.Div(c, layout.Grow(1))
		if f.doc().saving {
			fileStatusText(c, i18n.Text("fileWorkspace.saving")).Secondary()
		} else if f.editorDirty() {
			ui.Row(c, func() {
				fileStatusText(c, i18n.Text("fileWorkspace.unsavedShortcut", "shortcut", fileSaveShortcut())).
					Color(c.Theme.Warning.Text)
			}, layout.Shrink(0)).Semantics(a11y.RoleText, i18n.Text("fileWorkspace.unsaved"))
		}
	}, layout.Shrink(0), layout.MinW(0), layout.Middle(), layout.Gap(10), layout.PadVH(1, 2))
}

func fileSaveShortcut() string {
	if runtime.GOOS == "darwin" {
		return "⌘S"
	}
	return "Ctrl+S"
}

func fileStatusText(c *ui.Context, label string) *ui.Label {
	return ui.Text(c, label).Size(c.Theme.FontSizeSM).NoWrap().Ellipsis().Layout(layout.MinW(0))
}
