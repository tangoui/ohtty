package window

import (
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
)

func TestFileLeaveSingle(t *testing.T) {
	var w Window
	var group fileTabGroup
	tab := group.commitOpen(group.planOpen("draft.go", filePreviewTab))
	seedWorkspaceDocument(t, &tab.document)
	tab.document.text.Insert("draft")
	called := false
	if !w.confirmFileLeave([]workspaceLeaveTarget{{&group, tab}}, true, func(bool) { called = true }) {
		t.Fatal("confirmation did not intercept a dirty tab")
	}
	w.fileLeave.open = false
	driver := ui.NewDriver(w.workspaceLeaveDialog, ui.DriverOptions{Width: 500, Height: 300, Accessibility: true})
	driver.Frame()
	if called || !tab.document.dirty() || w.fileLeave != nil {
		t.Fatal("cancel lost the draft or ran the action")
	}
}

func TestFileLeaveMultiple(t *testing.T) {
	var w Window
	var group fileTabGroup
	a := group.commitOpen(group.planOpen("a.go", fileFixedTab))
	b := group.commitOpen(group.planOpen("b.go", fileFixedTab))
	c := group.commitOpen(group.planOpen("c.go", fileFixedTab))
	for _, tab := range []*fileTab{a, b, c} {
		seedWorkspaceDocument(t, &tab.document)
		tab.document.text.Insert("draft")
	}
	var follow func()
	var attempted []*fileTab
	leaveCalls := 0
	w.confirmFileLeave([]workspaceLeaveTarget{{&group, a}, {&group, b}, {&group, c}}, false, func(bool) { leaveCalls++ })
	send := func(_ *fileTabGroup, tab *fileTab, done func()) bool {
		attempted = append(attempted, tab)
		follow = done
		return true
	}
	w.saveFileLeave(w.fileLeave, send)
	w.applyWorkspaceSave(&a.document, a.document.text.Model.Buffer().AltVersion(), inspectionReply{data: &ipc.InspectionResult{
		File: &ipc.FilePreview{Revision: "saved"},
	}})
	follow()
	b.document.disk = &ipc.FilePreview{Revision: "conflict"}
	follow()
	if len(attempted) != 2 || attempted[0] != a || attempted[1] != b || leaveCalls != 0 ||
		a.document.dirty() || !b.document.dirty() || !c.document.dirty() || w.fileLeave == nil {
		t.Fatal("partial save must stop at the conflict and keep later drafts")
	}
}

func TestFileRootChangeDrafts(t *testing.T) {
	root := t.TempDir()
	newRoot := filepath.Join(root, "sub")
	if _, ok := filePathInRoot(root, "submarine/out.go", newRoot); ok {
		t.Fatal("sibling path survived the root change")
	}
	p, ok := filePathInRoot(root, "sub/in.go", newRoot)
	if !ok || p != "in.go" {
		t.Fatalf("inside path = %q, %v", p, ok)
	}
}
