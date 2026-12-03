package window

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestFileTabsPreferences(t *testing.T) {
	first := filePageKey{"s", "first"}
	second := filePageKey{"s", "second"}
	root := t.TempDir()
	var w Window
	a := w.restoreFileTabs(first, root, inspectionPreference{File: []byte("legacy.go"), FileRoot: root})
	b := w.restoreFileTabs(second, root, inspectionPreference{FileTabs: &fileTabsPreference{Root: root, Active: []byte("one.go"), Tabs: []fileTabPreference{
		{Path: []byte("one.go"), Fixed: true}, {Path: []byte{'n', 0xff}, Fixed: true},
		{Path: []byte("../escape")}, {Path: []byte("one.go")},
	}}})
	seedWorkspaceDocument(t, &b.active.document)
	b.active.document.text.Insert("private draft")
	w.persistFileTabs(a)
	w.persistFileTabs(b)
	data, err := json.Marshal(w.inspection.prefs)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]inspectionPreference
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	restored := w.restoreFileTabs(second, root, saved[second.tab])
	if restored.active.path != "one.go" || !restored.active.fixed || restored.active.document.text != nil ||
		!slices.Equal([]byte(restored.tabs[1].path), []byte{'n', 0xff}) || len(restored.tabs) != 2 {
		t.Fatalf("invalid restored preferences: %+v", restored)
	}
	if a.active.path != "legacy.go" || a.active.fixed || len(a.tabs) != 1 {
		t.Fatal("legacy preview was not migrated")
	}
	a.remove(a.active)
	w.persistFileTabs(a)
	if w.restoreFileTabs(first, root, w.inspection.prefs[first.tab]).active != nil {
		t.Fatal("empty preference resurrected a legacy preview")
	}
}

func TestFileTabsResumeDrafts(t *testing.T) {
	var v inspectionView
	page := filePageKey{"s", "first"}
	group := &fileTabGroup{owner: page}
	tab := group.commitOpen(group.planOpen("draft.go", fileFixedTab))
	seedWorkspaceDocument(t, &tab.document)
	tab.document.text.Insert("draft")
	editor := tab.document.text
	v.fileGroups = map[filePageKey]*fileTabGroup{page: group}
	v.files.activeDocument = &tab.document
	v.reset()
	if v.fileGroups[page].active.document.text != editor || !tab.document.dirty() || v.files.activeDocument != nil {
		t.Fatal("navigation must detach the view and keep the draft")
	}
}
