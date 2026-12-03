package window

import (
	"slices"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

type sessionTabs struct {
	ids    []string
	active string
}

func (t *sessionTabs) open(id string) {
	if id == "" {
		return
	}
	if !slices.Contains(t.ids, id) {
		t.ids = append(t.ids, id)
	}
	t.active = id
}

func (t *sessionTabs) close(id string) {
	index := slices.Index(t.ids, id)
	if index < 0 {
		return
	}
	t.ids = slices.Delete(t.ids, index, index+1)
	if t.active != id {
		return
	}
	t.active = ""
	if len(t.ids) > 0 {
		t.active = t.ids[max(index-1, 0)]
	}
}

func (t *sessionTabs) move(id, target string) {
	i, j := slices.Index(t.ids, id), slices.Index(t.ids, target)
	if i < 0 || j < 0 || i == j {
		return
	}
	t.ids = slices.Delete(t.ids, i, i+1)
	t.ids = slices.Insert(t.ids, j, id)
}

func (t *sessionTabs) reconcile(sessions []model.Session) {
	existing := make(map[string]bool, len(sessions))
	for _, session := range sessions {
		existing[session.ID] = true
	}
	for _, id := range slices.Clone(t.ids) {
		if !existing[id] {
			t.close(id)
		}
	}
	if !slices.Contains(t.ids, t.active) {
		t.active = ""
		if len(t.ids) > 0 {
			t.active = t.ids[0]
		}
	}
}

func (w *Window) currentTab(session *model.Session) *model.Tab {
	if w.aiInspectionTab != nil {
		return w.aiInspectionTab
	}
	return session.Tab(w.view.tab)
}

func (w *Window) loadCurrentTabs() {
	w.tabs.ids = w.tabs.ids[:0]
	if session := w.state.Session(w.view.session); session != nil {
		for _, entry := range w.conversationEntries(*session) {
			w.tabs.ids = append(w.tabs.ids, entry.tab.ID)
		}
	}
	w.tabs.active = w.view.tab
}

func (w *Window) activateTabLocally(id string) {
	if w.view.tab != id && w.activeFileGroup() == nil && w.confirmWorkspaceLeave(func() { w.activateTabLocally(id) }) {
		return
	}
	if w.view.tab != id {
		w.notificationFocus = ""
		if w.tabHistory == nil {
			w.tabHistory = make(map[string]string)
		}
		w.tabHistory[w.view.session] = w.view.tab
		w.view.tab, w.view.pane, w.view.maximized = id, "", ""
	}
	w.view.update(w.state.Sessions)
	w.loadCurrentTabs()
	w.focusPending = true
	w.tabScrollActive = true
	w.syncPanes()
	w.invalidate()
}

func (w *Window) selectTab(id string) {
	session := w.state.Session(w.view.session)
	if session.Tab(id) == nil || id != w.view.tab && w.activeFileGroup() == nil && w.confirmWorkspaceLeave(func() { w.selectTab(id) }) {
		return
	}
	w.activateTabLocally(id)
	if session.ActiveTab != id {
		w.call(ipc.Control{Op: "selectTab", SessionID: session.ID, TabID: id}, nil)
	}
}

func (w *Window) createTab(command model.Command) {
	w.createTabAt(command, "")
}

func (w *Window) createTabAt(command model.Command, directory string) {
	w.call(ipc.Control{Op: "createTab", SessionID: w.view.session, PaneID: w.recentTerminalPane(), Dir: directory, Command: command}, func(r ipc.Result) {
		w.customOpen, w.customTab, w.customCommand = false, false, ""
		w.activateTabLocally(r.TabID)
		w.setPane(r.PaneID)
	})
}

func (w *Window) recentTerminalPane() string {
	if w.view.pane != "" {
		return w.view.pane
	}
	if session := w.state.Session(w.view.session); session != nil {
		if tab := session.RecentTerminalTab(); tab != nil {
			if id := w.lastPanes[session.ID]; session.TabForPane(id) == tab {
				return id
			}
			if leaves := tab.Root.Leaves(); len(leaves) != 0 {
				return leaves[0]
			}
		}
	}
	return ""
}

func (w *Window) openInspectionTab(kind model.TabKind, relative []byte) {
	w.openInspectionTabIn(kind, relative, false)
}

func (w *Window) openInspectionTabIn(kind model.TabKind, relative []byte, sessionDirectory bool) {
	if w.activeFileGroup() == nil && w.confirmWorkspaceLeave(func() { w.openInspectionTabIn(kind, relative, sessionDirectory) }) {
		return
	}
	if current := w.currentTab(w.state.Session(w.view.session)); !sessionDirectory && current != nil && current.HostID != "" && w.remoteToolsAvailable() {
		if kind == model.FilesTab {
			kind = model.SFTPTab
		}
		w.openRemoteTab(kind, relative)
		return
	}
	if w.client == nil || w.view.session == "" || w.client.Welcome.Capabilities&ipc.TypedTabsV1 == 0 {
		return
	}
	req := ipc.Control{Op: "openInspectionTab", TabKind: kind,
		Inspect: ipc.InspectionRequest{Path: relative, UseSessionDir: sessionDirectory}}
	if tab := w.currentTab(w.state.Session(w.view.session)); !sessionDirectory && tab != nil && tab.IsTerminal() {
		req.PaneID = w.recentTerminalPane()
	}
	// Scoped: the sidebar menu selects a row just before opening, and the
	// tab bar's inspection reset for that row must not cancel this request.
	remote, session, origin := w.client, w.view.session, w.view.tab
	w.requestInspectionScoped("tabs:open", req, nil, func() bool {
		return w.client == remote && w.view.session == session && w.view.tab == origin
	}, func(reply inspectionReply) {
		if reply.err != nil {
			w.reportProblem(reply.err.Error())
			return
		}
		if reply.state != nil {
			w.update(*reply.state)
		}
		w.activateTabLocally(reply.tabID)
		if reply.data.Path != nil {
			if w.fileTabsEnabled() && kind == model.FilesTab {
				w.openFileInWorkspaceTab(reply.tabID, reply.data.Root.Path, string(reply.data.Path.Relative))
				return
			}
			pref := w.inspectionPreference()
			pref.File, pref.FileRoot = reply.data.Path.Relative, reply.data.Root.Path
			w.saveInspectionPreference(pref)
			if w.inspection.tab == reply.tabID && w.inspection.files.root.Path != "" {
				w.reloadFiles(w.inspection.files.source)
			}
		}
	})
}

func (w *Window) duplicateTab(session, tab string) {
	w.call(ipc.Control{Op: "duplicateTab", SessionID: session, TabID: tab}, func(r ipc.Result) {
		w.showSession(session)
		w.activateTabLocally(r.TabID)
		w.setPane(r.PaneID)
	})
}

func (w *Window) previousTab() {
	w.selectTab(w.tabHistory[w.view.session])
}

func (w *Window) closeTab(id string) {
	w.closeTabs([]string{id})
}

func (w *Window) closeOtherTabs(id string) {
	if session := w.state.Session(w.view.session); session != nil {
		var closing []string
		for _, entry := range w.conversationEntries(*session) {
			if entry.tab.ID != id {
				closing = append(closing, entry.members()...)
			}
		}
		w.closeTabs(closing)
	}
}

func (w *Window) closeTabsRight(id string) {
	if session := w.state.Session(w.view.session); session != nil {
		entries := w.conversationEntries(*session)
		if i := slices.IndexFunc(entries, func(entry conversationTab) bool { return entry.tab.ID == id }); i >= 0 {
			var closing []string
			for _, entry := range entries[i+1:] {
				closing = append(closing, entry.members()...)
			}
			w.closeTabs(closing)
		}
	}
}

func (w *Window) closeTabs(ids []string) {
	session := w.state.Session(w.view.session)
	if session == nil || len(ids) == 0 {
		return
	}
	if !w.fileTabsEnabled() && slices.Contains(ids, w.view.tab) && w.confirmWorkspaceLeave(func() { w.closeTabs(ids) }) {
		return
	}
	if len(ids) == len(session.Tabs) && slices.ContainsFunc(session.Tabs, func(tab model.Tab) bool { return !w.emptyChatTab(tab) }) {
		w.closeSession, w.closeID = true, session.ID
		return
	}
	fallback := w.closedTabFallback(*session, ids)
	for _, id := range ids {
		if tab := session.Tab(id); tab != nil {
			for _, pane := range tab.Panes {
				if pane.Status == model.Running {
					w.closeTabsPrompt, w.closeTabSession = true, session.ID
					w.closeTabIDs = slices.Clone(ids)
					w.closeTabFallback = fallback
					return
				}
			}
		}
	}
	w.submitCloseTabs(session.ID, ids, fallback)
}

func (w *Window) emptyChatTab(tab model.Tab) bool {
	if tab.Kind != model.ChatTab {
		return false
	}
	entry, ok := w.state.Conversations[tab.ConversationID]
	if !ok || entry.Owner.Surface != "chat" || entry.Title != "" || entry.Draft != "" || entry.DraftContext != "" || entry.ParentID != "" {
		return false
	}
	view := w.chats[tab.ConversationID]
	return view != nil && view.draftLoaded && view.title == "" && len(view.rows) == 0 &&
		view.draft == "" && view.context == "" && len(view.images) == 0 && !view.sending
}

func (w *Window) tabNumber(n int) {
	if n >= 0 && n < len(w.tabs.ids) {
		w.selectTab(w.tabs.ids[n])
	}
}

func (w *Window) cycleTab(delta int) {
	size := len(w.tabs.ids)
	if size == 0 {
		return
	}
	i := slices.Index(w.tabs.ids, w.tabs.active)
	w.tabNumber((i + delta + size) % size)
}

func (w *Window) sessionExpanded(id string) bool {
	if expanded, ok := w.expanded[id]; ok {
		return expanded
	}
	return false
}

func (w *Window) toggleSessionTree(id string) {
	if w.expanded == nil {
		w.expanded = make(map[string]bool)
	}
	w.expanded[id] = !w.sessionExpanded(id)
	w.persistSidebar()
}

func (w *Window) closedTabFallback(session model.Session, closing []string) string {
	if !slices.Contains(closing, w.view.tab) {
		return ""
	}
	for _, entry := range w.conversationEntries(session) {
		if entry.tab.ID != w.view.tab || entry.group == nil {
			continue
		}
		for _, id := range []string{entry.group.chat.ID, entry.group.terminal.tab.ID} {
			if id != "" && !slices.Contains(closing, id) {
				return id
			}
		}
	}
	return ""
}

func (w *Window) submitCloseTabs(session string, ids []string, fallback string) {
	var owners []filePageKey
	for _, id := range ids {
		owners = append(owners, filePageKey{session, id})
	}
	next := func(bool) {
		w.call(ipc.Control{Op: "closeTabs", SessionID: session, IDs: ids, NodeID: fallback}, func(result ipc.Result) {
			w.inspection.dropFileGroups(owners)
			if result.TabID != "" && w.view.session == session {
				w.activateTabLocally(result.TabID)
			}
		})
	}
	if !w.confirmFileLeave(w.workspaceLeaveTargets(owners), false, next) {
		next(false)
	}
}

func (v *inspectionView) dropFileGroups(owners []filePageKey) {
	for _, owner := range owners {
		if group := v.fileGroups[owner]; group != nil {
			for _, tab := range group.tabs {
				tab.document.close()
			}
			delete(v.fileGroups, owner)
		}
	}
}
