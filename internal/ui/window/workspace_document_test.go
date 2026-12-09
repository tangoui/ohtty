package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui/editor"
)

func seedWorkspaceDocument(t *testing.T, document *workspaceDocument) {
	t.Helper()
	document.name = "test.go"
	document.preview = &ipc.FilePreview{Revision: "original"}
	document.text = editor.NewState("original", document.name, nil)
	document.savedVersion = document.text.Model.Buffer().AltVersion()
	t.Cleanup(document.close)
}

func TestWorkspaceDocumentPerTab(t *testing.T) {
	var a, b workspaceDocument
	seedWorkspaceDocument(t, &a)
	seedWorkspaceDocument(t, &b)
	a.text.Insert("draft")
	a.markdown, a.imageScale = true, 2
	a.disk = &ipc.FilePreview{Revision: "conflict"}
	if a.text == b.text || !a.dirty() || b.dirty() || b.disk != nil || b.markdown || b.imageScale != 0 {
		t.Fatal("document state leaked to another tab")
	}
}

func TestFileDocumentSaveReplyOwnership(t *testing.T) {
	var w Window
	var group fileTabGroup
	a := group.commitOpen(group.planOpen("a.go", fileFixedTab))
	b := group.commitOpen(group.planOpen("b.go", fileFixedTab))
	seedWorkspaceDocument(t, &a.document)
	seedWorkspaceDocument(t, &b.document)
	a.document.text.Insert("first")
	version := a.document.text.Model.Buffer().AltVersion()
	group.activate(b)
	a.document.text.Insert("second")
	w.applyWorkspaceSave(&a.document, version, inspectionReply{data: &ipc.InspectionResult{
		File: &ipc.FilePreview{Revision: "saved"},
	}})
	if !a.document.dirty() || b.document.dirty() || b.document.preview.Revision != "original" {
		t.Fatal("save reply must mark only its submitted version and document")
	}
	w.applyWorkspaceSave(&a.document, a.document.text.Model.Buffer().AltVersion(), inspectionReply{data: &ipc.InspectionResult{
		File: &ipc.FilePreview{Revision: "saved again"},
	}})
	if a.document.dirty() {
		t.Fatal("second save must clear the submitted draft")
	}
}
