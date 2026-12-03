package window

import (
	"fmt"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
)

const fileTabLimit = 12

type filePageKey struct{ session, tab string }

type fileOpenMode uint8

const (
	filePreviewTab fileOpenMode = iota
	fileFixedTab
)

type fileTab struct {
	id, used uint64
	path     string
	fixed    bool
	document workspaceDocument
}

type fileOpenPlan struct {
	path              string
	mode              fileOpenMode
	existing, replace *fileTab
	full              bool
}

type fileTabGroup struct {
	owner        filePageKey
	root         string
	tabs         []*fileTab
	active       *fileTab
	sequence     uint64
	revealActive bool
	changingRoot bool
}

func (g *fileTabGroup) planOpen(name string, mode fileOpenMode) fileOpenPlan {
	plan := fileOpenPlan{path: name, mode: mode}
	for _, tab := range g.tabs {
		if tab.path == name {
			plan.existing = tab
			return plan
		}
		if mode == filePreviewTab && !tab.fixed {
			plan.replace = tab
		}
	}
	if plan.replace != nil || len(g.tabs) < fileTabLimit {
		return plan
	}
	for _, tab := range g.tabs {
		if !tab.document.dirty() && !tab.document.saving && (plan.replace == nil || tab.used < plan.replace.used) {
			plan.replace = tab
		}
	}
	plan.full = plan.replace == nil
	return plan
}

func (g *fileTabGroup) commitOpen(plan fileOpenPlan) *fileTab {
	if plan.full || plan.path == "" {
		return nil
	}
	tab := plan.existing
	if tab == nil {
		index := slices.Index(g.tabs, plan.replace)
		g.remove(plan.replace)
		g.sequence++
		tab = &fileTab{id: g.sequence, path: plan.path}
		if index >= 0 {
			g.tabs = slices.Insert(g.tabs, index, tab)
		} else {
			g.tabs = append(g.tabs, tab)
		}
	}
	tab.fixed = tab.fixed || plan.mode == fileFixedTab
	g.activate(tab)
	return tab
}

func (g *fileTabGroup) contains(tab *fileTab) bool {
	return tab != nil && slices.Contains(g.tabs, tab)
}

func (g *fileTabGroup) remove(tab *fileTab) {
	index := slices.Index(g.tabs, tab)
	if index < 0 {
		return
	}
	g.tabs = slices.Delete(g.tabs, index, index+1)
	tab.document.close()
	if g.active == tab {
		g.active = nil
		for _, remaining := range g.tabs {
			if g.active == nil || remaining.used > g.active.used {
				g.active = remaining
			}
		}
	}
}

func (g *fileTabGroup) activate(tab *fileTab) {
	g.sequence++
	tab.used = g.sequence
	g.active = tab
	g.revealActive = true
}

func (g *fileTabGroup) activeTab() *fileTab { return g.active }

func (g *fileTabGroup) pinEdited(tab *fileTab) {
	if tab.document.dirty() {
		tab.fixed = true
	}
}

func (w *Window) fileTabsEnabled() bool {
	const all = ipc.GitV1 | ipc.FilesWorkbenchV1 | ipc.FileDocumentV1 | ipc.FilesWorkbenchTabsV1
	return w.client != nil && w.client.Welcome.Capabilities&all == all
}

func (w *Window) activeFileGroup() *fileTabGroup {
	if !w.fileTabsEnabled() || w.inspection.page != filesPage {
		return nil
	}
	owner := filePageKey{session: w.view.session, tab: w.view.tab}
	group := w.inspection.fileGroups[owner]
	if group == nil || group.root != w.inspection.files.root.Path {
		return nil
	}
	return group
}

func (w *Window) attachFileGroup() {
	if !w.fileTabsEnabled() || w.inspection.files.root.Path == "" {
		return
	}
	v := &w.inspection
	if v.fileGroups == nil {
		v.fileGroups = make(map[filePageKey]*fileTabGroup)
	}
	owner := filePageKey{session: w.view.session, tab: w.view.tab}
	group := v.fileGroups[owner]
	if group == nil {
		group = w.restoreFileTabs(owner, v.files.root.Path, v.prefs[owner.tab])
		v.fileGroups[owner] = group
	}
	if group.root == v.files.root.Path && group.active != nil && v.files.activeDocument != &group.active.document {
		w.selectWorkspaceFile(group, group.active)
	}
}

func workspaceTabRequest(group *fileTabGroup, tab *fileTab, op string) ipc.Control {
	return ipc.Control{Op: op, SessionID: group.owner.session, TabID: group.owner.tab,
		Inspect: ipc.InspectionRequest{Path: []byte(tab.path), Root: group.root, TrackDocument: true, UseSessionDir: true}}
}

func (w *Window) requestFileDocument(group *fileTabGroup, tab *fileTab, key string, req ipc.Control, ready func(inspectionReply)) bool {
	root, name := group.root, tab.path
	if key == "read" {
		key = activeDocumentRead
	} else {
		key = fmt.Sprintf("files:docwrite:%q:%q:%d", group.owner.session, group.owner.tab, tab.id)
	}
	return w.requestInspectionScoped(key, req, nil, func() bool {
		return w.inspection.fileGroups[group.owner] == group && group.contains(tab) &&
			group.root == root && tab.path == name
	}, ready)
}

func (w *Window) openWorkspaceFile(name string, line int, markdown bool, mode fileOpenMode) {
	group := w.activeFileGroup()
	if group == nil {
		w.chooseLegacyWorkspaceFile(name, line, markdown)
		return
	}
	if group.changingRoot {
		return
	}
	plan := group.planOpen(name, mode)
	if plan.full {
		w.reportProblem(i18n.Text("fileWorkspace.tabLimit"))
		return
	}
	if plan.replace != nil && (plan.replace.document.dirty() || plan.replace.document.saving) {
		w.confirmFileLeave([]workspaceLeaveTarget{{group, plan.replace}}, true, func(bool) {
			if w.activeFileGroup() == group && group.contains(plan.replace) {
				w.applyWorkspaceOpen(group, group.planOpen(name, mode), line, markdown)
			}
		})
		return
	}
	w.applyWorkspaceOpen(group, plan, line, markdown)
}

func (w *Window) applyWorkspaceOpen(group *fileTabGroup, plan fileOpenPlan, line int, markdown bool) {
	tab := group.commitOpen(plan)
	if tab == nil {
		return
	}
	tab.document.markdown = markdown
	if line > 0 {
		tab.document.previewLine = line
	}
	w.rememberFileTabOpen(group, tab)
	w.selectWorkspaceFile(group, tab)
}

func (w *Window) rememberFileTabOpen(group *fileTabGroup, tab *fileTab) {
	view := &w.inspection
	pref := view.prefs[group.owner.tab]
	pref.rememberOpenedFile(group.root, tab.path)
	if view.prefs == nil {
		view.prefs = make(map[string]inspectionPreference)
	}
	view.prefs[group.owner.tab] = pref
}

func (w *Window) selectWorkspaceFile(group *fileTabGroup, tab *fileTab) {
	if !group.contains(tab) {
		return
	}
	f := &w.inspection.files
	changed := f.activeDocument != &tab.document
	if changed {
		w.inspection.stopActiveDocumentRead()
	}
	group.activate(tab)
	f.activeDocument = &tab.document
	w.selectWorkspaceFileInTree(tab.path)
	if changed || tab.document.preview == nil && !tab.document.loading {
		w.loadActiveFileTab(group, time.Now())
	}
	w.persistFileTabs(group)
	w.invalidate()
}

type fileTabPreference struct {
	Path  []byte
	Fixed bool
}

type fileTabsPreference struct {
	Root   string
	Tabs   []fileTabPreference
	Active []byte
}

func (w *Window) persistFileTabs(group *fileTabGroup) {
	view := &w.inspection
	pref := view.prefs[group.owner.tab]
	open := &fileTabsPreference{Root: group.root}
	for _, tab := range group.tabs {
		open.Tabs = append(open.Tabs, fileTabPreference{Path: []byte(tab.path), Fixed: tab.fixed})
	}
	if group.active != nil {
		open.Active = []byte(group.active.path)
	}
	pref.FileTabs = open
	pref.FileRoot, pref.File = group.root, open.Active
	if view.prefs == nil {
		view.prefs = make(map[string]inspectionPreference)
	}
	view.prefs[group.owner.tab] = pref
	w.persistSidebar()
}

func (w *Window) restoreFileTabs(owner filePageKey, root string, pref inspectionPreference) *fileTabGroup {
	group := &fileTabGroup{owner: owner, root: root}
	stored := pref.FileTabs
	if stored == nil && pref.FileRoot == root && validFileGitPath(string(pref.File)) {
		stored = &fileTabsPreference{Root: root, Tabs: []fileTabPreference{{Path: pref.File}}, Active: pref.File}
	}
	if stored == nil || stored.Root != root {
		return group
	}
	seen := make(map[string]bool)
	var seenPreview bool
	var active *fileTab
	for _, entry := range stored.Tabs {
		key := string(entry.Path)
		if !validFileGitPath(key) || seen[key] || (!entry.Fixed && seenPreview) {
			continue
		}
		seen[key] = true
		seenPreview = seenPreview || !entry.Fixed
		mode := filePreviewTab
		if entry.Fixed {
			mode = fileFixedTab
		}
		tab := group.commitOpen(group.planOpen(key, mode))
		if key == string(stored.Active) {
			active = tab
		}
		if len(group.tabs) == fileTabLimit {
			break
		}
	}
	if active == nil && len(group.tabs) > 0 {
		active = group.tabs[0]
	}
	if active != nil {
		group.activate(active)
	}
	return group
}

func (v *inspectionView) closeFileGroups() {
	for _, group := range v.fileGroups {
		for _, tab := range group.tabs {
			tab.document.close()
		}
	}
	v.fileGroups = nil
	v.cancelCalls("")
}

func (w *Window) openFileInWorkspaceTab(tabID, root, name string) {
	if !validFileGitPath(name) || w.view.tab != tabID {
		return
	}
	if w.activeFileGroup() != nil {
		w.openWorkspaceFile(name, 0, false, filePreviewTab)
		return
	}
	owner := filePageKey{session: w.view.session, tab: tabID}
	if w.inspection.fileGroups == nil {
		w.inspection.fileGroups = make(map[filePageKey]*fileTabGroup)
	}
	group := w.restoreFileTabs(owner, root, w.inspection.prefs[tabID])
	w.inspection.fileGroups[owner] = group
	if tab := group.commitOpen(group.planOpen(name, filePreviewTab)); tab != nil {
		w.rememberFileTabOpen(group, tab)
	}
	w.persistFileTabs(group)
}
