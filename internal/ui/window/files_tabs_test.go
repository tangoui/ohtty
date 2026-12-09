package window

import (
	"fmt"
	"testing"
)

func TestFileTabRules(t *testing.T) {
	var group fileTabGroup
	open := func(name string, mode fileOpenMode) *fileTab {
		return group.commitOpen(group.planOpen(name, mode))
	}
	first := open("a.go", filePreviewTab)
	preview := open("b.go", filePreviewTab)
	if first == preview || len(group.tabs) != 1 || preview.fixed {
		t.Fatal("single click must replace the previous preview")
	}
	if fixed := open("b.go", fileFixedTab); fixed != preview || !fixed.fixed || len(group.tabs) != 1 {
		t.Fatal("double click must pin the existing preview")
	}
	draft := open("c.go", filePreviewTab)
	seedWorkspaceDocument(t, &draft.document)
	draft.document.text.Insert("draft")
	group.pinEdited(draft)
	draft.document.text.Undo()
	if !draft.fixed || draft.document.dirty() {
		t.Fatal("undo must keep the tab pinned")
	}
}

func TestFileTabLimit(t *testing.T) {
	var group fileTabGroup
	for n := range 12 {
		group.commitOpen(group.planOpen(fmt.Sprintf("%02d.go", n), fileFixedTab))
	}
	group.activate(group.tabs[0])
	dirty := group.tabs[1]
	seedWorkspaceDocument(t, &dirty.document)
	dirty.document.text.Insert("draft")
	evicted := group.tabs[2]
	group.commitOpen(group.planOpen("new.go", fileFixedTab))
	if len(group.tabs) != 12 || group.contains(evicted) || !group.contains(dirty) {
		t.Fatal("did not evict the least recently used clean tab")
	}
	for _, tab := range group.tabs {
		if tab.document.text == nil {
			seedWorkspaceDocument(t, &tab.document)
			tab.document.text.Insert("draft")
		}
	}
	active := group.activeTab()
	if group.commitOpen(group.planOpen("overflow.go", filePreviewTab)) != nil || group.activeTab() != active || len(group.tabs) != 12 {
		t.Fatal("all-dirty group changed on overflow")
	}
	if group.commitOpen(group.planOpen(dirty.path, filePreviewTab)) != dirty {
		t.Fatal("all-dirty group cannot select an open file")
	}
}
