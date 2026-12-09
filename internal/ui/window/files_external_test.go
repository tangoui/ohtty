package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestFileTabsRename(t *testing.T) {
	var w Window
	var group fileTabGroup
	a := group.commitOpen(group.planOpen("foo/a.go", fileFixedTab))
	b := group.commitOpen(group.planOpen("foobar/a.go", fileFixedTab))
	seedWorkspaceDocument(t, &a.document)
	a.document.text.Insert("draft")
	editor := a.document.text
	w.renameWorkspaceFiles(&group, "foo", "renamed")
	if a.path != "renamed/a.go" || b.path != "foobar/a.go" || a.document.text != editor ||
		!a.document.dirty() || string(w.inspection.prefs[""].FileTabs.Tabs[0].Path) != "renamed/a.go" {
		t.Fatal("rename did not preserve identity, content, or the correct path")
	}
}

func TestFileTabsMissing(t *testing.T) {
	var w Window
	var group fileTabGroup
	clean := group.commitOpen(group.planOpen("clean.go", fileFixedTab))
	draft := group.commitOpen(group.planOpen("draft.go", filePreviewTab))
	seedWorkspaceDocument(t, &draft.document)
	draft.document.text.Insert("draft")
	editor := draft.document.text
	w.markWorkspaceFileMissing(&group, clean)
	w.markWorkspaceFileMissing(&group, draft)
	if group.contains(clean) || group.active != draft || draft.document.text != editor ||
		!draft.document.dirty() || !draft.document.deleted || !draft.fixed {
		t.Fatal("deletion must close clean tabs and preserve dirty tabs")
	}
	w.applyFileDocumentReply(&group, draft, inspectionReply{data: &ipc.InspectionResult{
		DocumentIdentity: "different", File: &ipc.FilePreview{Revision: "replacement"},
	}})
	if !draft.document.deleted || draft.document.writable() || draft.document.text != editor {
		t.Fatal("a replacement at the old path must not adopt the draft")
	}
}

func TestFileTabsSaveAs(t *testing.T) {
	var w Window
	var group fileTabGroup
	tab := group.commitOpen(group.planOpen("old.go", fileFixedTab))
	seedWorkspaceDocument(t, &tab.document)
	tab.document.text.Insert("first edit")
	tab.document.deleted = true
	version := tab.document.text.Model.Buffer().AltVersion()
	tab.document.text.Insert("second edit")
	w.applyWorkspaceSaveAs(&group, tab, "new.go", version, inspectionReply{data: &ipc.InspectionResult{
		DocumentIdentity: "new", File: &ipc.FilePreview{Revision: "new"},
	}})
	if tab.path != "new.go" || tab.document.deleted || tab.document.identity != "new" || !tab.document.dirty() {
		t.Fatal("save as must update the path and preserve edits made after submission")
	}
}
