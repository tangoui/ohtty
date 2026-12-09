package window

import (
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/layout"
)

func TestFileEditorDeletedStatusAndDiffAction(t *testing.T) {
	const name = "notes.go"
	w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.LocalHello().Capabilities}}}
	f := &w.inspection.files
	f.doc().deleted = true
	applyGit := func(changes ...ipc.GitChange) {
		f.applyGitStatus(inspectionReply{data: &ipc.InspectionResult{
			Status: &ipc.GitStatus{Repository: true, Changes: changes},
		}})
	}
	applyGit(ipc.GitChange{Path: []byte(name), Worktree: "?"})
	d := ui.NewDriver(func(c *ui.Context) {
		w.fileEditorHeader(c, name)
		w.fileEditorStatus(c, name)
	}, ui.DriverOptions{Accessibility: true})
	d.Frame()
	deleted := i18n.Text("fileWorkspace.deleted")
	added := i18n.Text("fileWorkspace.gitA")
	viewChanges := i18n.Text("fileWorkspace.viewChanges")
	if _, ok := d.A11yFind(a11y.RoleText, deleted); !ok {
		t.Fatal("the status bar does not report that the file was deleted")
	}
	if _, ok := d.A11yFind(a11y.RoleText, added); ok {
		t.Fatal("the status bar still reports the old Git mark")
	}
	applyGit(ipc.GitChange{Path: []byte(name), Worktree: "D"})
	d.Frame()
	if _, ok := d.A11yFind(a11y.RoleButton, viewChanges); !ok {
		t.Fatal("a tracked deletion should still offer its Git diff")
	}
	applyGit(ipc.GitChange{Path: []byte("other.go"), Worktree: "M"})
	d.Frame()
	if _, ok := d.A11yFind(a11y.RoleButton, viewChanges); ok {
		t.Fatal("the diff action remained after Git dropped this path")
	}
}

func TestFileEditorChrome(t *testing.T) {
	const key = "internal/ui/window/main.go"
	w := Window{client: &client.Client{Welcome: ipc.Welcome{
		Capabilities: ipc.FilesWorkbenchV1 | ipc.GitV1 | ipc.TypedTabsV1 | ipc.FileActionsV1,
	}}}
	w.view.tab = "file"
	w.saveInspectionPreference(inspectionPreference{File: []byte(key)})
	f := &w.inspection.files
	f.doc().preview = &ipc.FilePreview{Data: []byte("package main"), Size: 12}
	f.doc().name = key
	f.git.index = indexFileGitStatus(&ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{
		{Path: []byte(key), Worktree: "M"},
	}})
	t.Cleanup(f.closePreview)
	d := ui.NewDriver(func(c *ui.Context) { ui.Column(c, func() { w.filePreview(c) }, layout.Fill()) },
		ui.DriverOptions{Width: 460, Height: 390, Accessibility: true})
	d.Settle()
	find := func(role a11y.Role, name string) *a11y.Node {
		t.Helper()
		node, ok := d.A11yFind(role, name)
		if !ok {
			t.Fatalf("missing %q", name)
		}
		return node
	}
	diff := find(a11y.RoleButton, "看改动")
	term := find(a11y.RoleButton, "在终端打开")
	edit := find(a11y.RoleTextbox, "文件预览")
	cursor := find(a11y.RoleText, "行 1，列 1")
	header := find(a11y.RoleText, "internal › ui › window › main.go")
	if header.Bounds.X+header.Bounds.W > diff.Bounds.X || diff.Bounds.X+diff.Bounds.W > term.Bounds.X ||
		edit.Bounds.Y+edit.Bounds.H > cursor.Bounds.Y+1 {
		t.Fatalf("path, actions or status overlap: %+v %+v %+v %+v", header.Bounds, diff.Bounds, term.Bounds, cursor.Bounds)
	}
	f.doc().text.Insert("// Draft")
	d.Frame()
	find(a11y.RoleText, "未保存的修改")
	f.git = fileGitState{}
	d.Frame()
	if _, ok := d.A11yFind(a11y.RoleButton, "看改动"); ok {
		t.Fatal("clean file has a diff action")
	}
	f.closePreview()
	w.state.Sessions = []model.Session{}
	d.Frame()
	placeholder := find(a11y.RoleText, "选择文件以预览").Bounds
	if midpoint := placeholder.Y + placeholder.H/2; midpoint < 175 || midpoint > 235 {
		t.Fatalf("placeholder not centered: %+v", placeholder)
	}
}

func TestFileEditorWrapAndCursor(t *testing.T) {
	original := "package p\r\n变量 := 1\r\n" + strings.Repeat("long ", 300) + "\r\n"
	var w Window
	f := &w.inspection.files
	f.doc().text = editor.NewState(original, "main.go", nil)
	t.Cleanup(f.closePreview)
	state := f.doc().text
	applyFileWordWrap(state, true)
	if state.WordWrap() != editor.WrapOn {
		t.Fatal("file editor should wrap by default")
	}
	state.Insert("// draft\n")
	head := state.Snapshot().LineStart(2) + len("变量")
	state.SetSelections([]editor.Selection{{Anchor: head, Head: head}})
	if line, col := fileEditorPosition(state); line != 3 || col != 3 {
		t.Fatalf("logical line/column = %d/%d", line, col)
	}
	version := state.Model.Buffer().AltVersion()
	w.setFileWrap(false)
	if f.doc().text != state || state.WordWrap() != editor.WrapOff || state.Primary().Head != head ||
		version != state.Model.Buffer().AltVersion() {
		t.Fatal("toggling wrap changed the draft or caret")
	}
	state.ToggleWordWrap()
	w.setFileWrap(false)
	if state.WordWrap() != editor.WrapOff {
		t.Fatal("menu should override the editor shortcut")
	}
	if !state.Undo() || state.Snapshot().TextWithEOL() != original {
		t.Fatal("soft wrap discarded undo history or changed on-disk line endings")
	}
}

func TestFileEditorMinimapPreference(t *testing.T) {
	var w Window
	f := &w.inspection.files
	f.doc().text = editor.NewState("package p\n", "main.go", nil)
	t.Cleanup(f.closePreview)
	state := f.doc().text
	if !state.Options.Minimap.Enabled || w.inspectionPreference().NoFileMinimap {
		t.Fatal("the minimap should be on by default")
	}
	w.setFileMinimap(false)
	if state.Options.Minimap.Enabled || !w.inspectionPreference().NoFileMinimap {
		t.Fatal("turning the minimap off did not reach the open editor and the saved preference")
	}

	// A document opened later follows the saved preference.
	f.closePreview()
	f.doc().name = "later.go"
	f.doc().preview = &ipc.FilePreview{Data: []byte("package later\n")}
	d := ui.NewDriver(func(c *ui.Context) { w.workspaceDocumentView(c) }, ui.DriverOptions{Width: 600, Height: 400})
	d.Frame()
	if f.doc().text == nil || f.doc().text.Options.Minimap.Enabled {
		t.Fatal("a newly opened document ignored the minimap preference")
	}
	w.setFileMinimap(true)
	if !f.doc().text.Options.Minimap.Enabled {
		t.Fatal("turning the minimap back on did not reach the editor")
	}
}

func TestFileViewMenuTogglesMinimap(t *testing.T) {
	var w Window
	d := ui.NewDriver(func(c *ui.Context) { w.fileViewMenu(c, nil) }, ui.DriverOptions{Width: 400, Height: 300, Accessibility: true})
	click := func(role a11y.Role, name string) {
		t.Helper()
		d.Frame()
		node, ok := d.A11yFind(role, name)
		if !ok {
			t.Fatalf("missing %q", name)
		}
		d.Click(geom.Pt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2))
		d.Settle()
	}
	click(a11y.RoleButton, i18n.Text("fileWorkspace.view"))
	item, ok := d.A11yFind(a11y.RoleMenuItem, i18n.Text("fileWorkspace.minimap"))
	if !ok || item.States&a11y.Checked == 0 {
		t.Fatal("the view menu should list the minimap as on")
	}
	click(a11y.RoleMenuItem, i18n.Text("fileWorkspace.minimap"))
	if !w.inspectionPreference().NoFileMinimap {
		t.Fatal("unchecking the minimap did not save the preference")
	}
}
