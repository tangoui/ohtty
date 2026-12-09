package window

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
)

// Scroll children share the scroll box's hit area. Let the row that owns the
// click supply its menu, then check the scroll viewport before opening it.
func (w *Window) sidebarContextFor(c *ui.Context, id ui.ID, menu func() ([]ui.MenuItem, func(string))) {
	if w.client == nil {
		return
	}
	if point, ok := c.ContextMenuFor(id); ok {
		w.sidebarContext = func() {
			items, action := menu()
			if len(items) > 0 {
				contextMenuAt(c, id, point, items, action)
			}
		}
	}
}

func (w *Window) sidebarCopy(value string) {
	if w.manager != nil {
		w.fileActionError(clipboard.WriteText(w.manager.app, value))
	}
}

func (w *Window) sidebarReveal(path string) {
	if w.manager != nil {
		w.fileActionError(shell.RevealPath(w.manager.app, path))
	}
}

func sidebarRevealLabel() string {
	if runtime.GOOS == "darwin" {
		return i18n.Text("sidebar.revealInFinder")
	}
	return i18n.Text("sidebar.revealInFileManager")
}

func localizedRemoteFilesEntry() ui.MenuItem {
	item := remoteFilesEntry
	item.Label = i18n.Text("sidebar.openRemoteFiles")
	return item
}

func (w *Window) sidebarTabMenu(s model.Session, entry conversationTab, title string) ([]ui.MenuItem, func(string)) {
	tab := entry.tab
	pane := entry.pane
	if pane == nil && tab.IsTerminal() {
		pane = s.Pane(w.view.pane)
		if pane == nil || s.TabForPane(pane.ID) != s.Tab(tab.ID) {
			if leaves := tab.Root.Leaves(); len(leaves) > 0 {
				pane = s.Pane(leaves[0])
			}
		}
	}
	directory := w.tabDirectory(s, tab)
	if pane != nil && pane.CurrentDir != "" {
		directory = pane.CurrentDir
	}
	local := tab.HostID == "" && (pane == nil || !pane.CurrentDirRemote)
	tool := pane != nil && pane.Command.Kind == model.ToolOperation
	paneRow := pane != nil && entry.group != nil && len(tab.Panes) > 1
	pending := entry.group != nil && entry.group.conversation.PendingHandoff.ID != "" &&
		entry.group.conversation.PendingHandoff.Problem == ""
	items := []ui.MenuItem{
		{Key: "open", Label: i18n.Text("sidebar.open"), Icon: lucide.ArrowUpRight},
		{Key: "rename", Label: i18n.Text("sidebar.rename"), Icon: lucide.Pencil},
	}
	chat := w.state.Conversations[tab.ConversationID]
	if tab.Kind == model.ChatTab && chat.CWD != "" {
		directory = chat.CWD
	}
	if paneRow {
		items[0].Label, items[0].Icon = i18n.Text("sidebar.focus"), lucide.Focus
		items = append(items, w.sidebarMaximizeItem(s.ID, tab.ID, pane.ID))
	}
	if !tool && !pending && !paneRow && (tab.Kind != model.ChatTab || w.chatPickerCapable(chat.Key.AgentID)) {
		items = append(items, ui.MenuItem{Key: "duplicate", Label: i18n.Text("sidebar.duplicateTab"), Icon: lucide.CopyPlus})
	}
	if !tool && !pending && pane != nil && !pane.ChatOpen && tab.IsTerminal() &&
		(w.view.session != s.ID || w.view.tab != tab.ID || w.view.maximized == "") {
		items = append(items,
			ui.MenuItem{Key: "split-right", Label: i18n.Text("sidebar.splitRight"), Icon: lucide.Columns2, Shortcut: "⌘D"},
			ui.MenuItem{Key: "split-down", Label: i18n.Text("sidebar.splitDown"), Icon: lucide.Rows2, Shortcut: "⌘⇧D"})
	}
	if tool && pane.CanRerunToolOperation() && w.agentToolsSupported() && !w.agentTools.pending &&
		(tab.Kind != model.SSHTab || w.remoteToolsAvailable()) {
		items = append(items, ui.MenuItem{Key: "retry", Label: i18n.Text("sidebar.rerun"), Icon: lucide.RotateCw})
	}

	var actions []ui.MenuItem
	conversationID := tab.ConversationID
	if entry.group != nil {
		conversation := entry.group.conversation
		conversationID = conversation.Key.NativeID
		if conversationID == "" && pane != nil {
			conversationID = pane.AgentID
		}
		if conversationID == "" {
			conversationID = conversation.ID
		}
		current := entry.surface()
		for _, item := range w.conversationMenuItems(s, entry) {
			switch item.Key {
			case "terminal", "chat":
				if item.Disabled || !w.canHandoffChat() || item.Key == current {
					continue
				}
				item.Shortcut = "⌘⇧J"
			case "fork":
				if item.Disabled || !w.canHandoffChat() {
					continue
				}
			default:
				continue
			}
			actions = append(actions, item)
		}
	} else if pane != nil && !tool {
		conversationID = pane.AgentID
		if w.canHandoffChat() && terminalChatEligible(&tab, pane) {
			if item := w.terminalChatMenuItem(s, *pane, "chat", i18n.Text("sidebar.continueInChat"), "⌘⇧J"); !item.Disabled {
				actions = append(actions, item)
			}
		}
		provider := paneConversationProvider(*pane)
		if w.canHandoffChat() && agent.ValidSessionID(provider, pane.AgentID) && agent.SessionSupportFor(provider).Fork == agent.Supported {
			actions = append(actions, ui.MenuItem{Key: "fork", Label: i18n.Text("sidebar.forkConversation"), Icon: lucide.GitFork})
		}
	}
	if conversationID != "" && w.manager != nil {
		actions = append(actions, ui.MenuItem{Key: "copy-id", Label: i18n.Text("sidebar.copyConversationID"), Icon: lucide.Copy})
	}
	if len(actions) != 0 {
		items = append(items, ui.MenuItem{Divider: true})
		items = append(items, actions...)
	}
	if !pending {
		items = append(items, w.sidebarOpenItems(tab)...)
	}
	if directory != "" && w.manager != nil {
		items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "copy-dir", Label: i18n.Text("sidebar.copyWorkingDirectory"), Icon: lucide.Copy})
		if local && filepath.IsAbs(directory) {
			items = append(items, ui.MenuItem{Key: "reveal", Label: sidebarRevealLabel(), Icon: lucide.FolderOpen})
		}
	}
	if tab.HostID != "" {
		if host := w.state.SSHHost(tab.HostID); host != nil {
			if tab.Kind == model.SSHTab && w.remoteToolsAvailable() && host.TransferConfig().Enabled {
				items = append(items, localizedRemoteFilesEntry())
			}
			items = append(items, ui.MenuItem{Key: "appearance", Label: i18n.Text("sidebar.hostAppearance"), Icon: lucide.Palette})
		}
	}

	if !pending && !paneRow {
		var destinations []ui.MenuItem
		for _, destination := range w.state.Sessions {
			if destination.ID != s.ID {
				destinations = append(destinations, ui.MenuItem{Key: "move:" + destination.ID, Label: w.sessionTitle(destination)})
			}
		}
		if len(destinations) > 0 {
			items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "move", Label: i18n.Text("sidebar.moveToOtherSession"), Icon: lucide.FolderInput, Children: destinations})
		}
	}
	if !pending {
		label := i18n.Text("sidebar.closeTab")
		if tool && pane.Status != model.Running {
			label = i18n.Text("sidebar.close")
		} else if paneRow {
			label = i18n.Text("sidebar.closePane")
		}
		items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "close", Label: label, Icon: lucide.X, Danger: true})
		if !paneRow && len(w.conversationEntries(s)) > 1 {
			items = append(items, ui.MenuItem{Key: "other", Label: i18n.Text("sidebar.closeOtherTabs"), Icon: lucide.X, Danger: true})
		}
	}

	return items, func(key string) {
		if target, ok := strings.CutPrefix(key, "move:"); ok {
			w.call(ipc.Control{Op: "transferTab", SessionID: s.ID, TabID: tab.ID, IDs: entry.members(), NodeID: target}, func(result ipc.Result) {
				w.showSession(result.SessionID)
				w.activateTabLocally(result.TabID)
			})
			return
		}
		if host, ok := strings.CutPrefix(key, "ssh:"); ok {
			w.showSession(s.ID)
			w.openSSHHostTerminal(host)
			return
		}
		if entry.group != nil && (key == "chat" || key == "terminal" || key == "fork" || key == "close") {
			w.conversationAction(s, entry, key)
			return
		}
		switch key {
		case "open":
			w.selectConversationEntry(s.ID, entry)
		case "maximize":
			w.toggleSidebarPaneMax(s.ID, tab.ID, pane.ID)
		case "rename":
			w.showSession(s.ID)
			w.activateTabLocally(tab.ID)
			if paneRow {
				w.setPane(pane.ID)
				w.renamePaneID, w.renamePaneName, w.renamePaneFocus = pane.ID, pane.Name, true
			} else {
				w.beginTabRename(tab.ID, title)
			}
		case "duplicate":
			w.duplicateSidebarTab(s, tab, pane, directory)
		case "split-right", "split-down":
			direction := model.Across
			if key == "split-down" {
				direction = model.Down
			}
			w.showSession(s.ID)
			w.activateTabLocally(tab.ID)
			w.setPane(pane.ID)
			w.split(direction)
		case "retry":
			w.previewAgentToolRetry(s.ID, tab.ID, pane.ID)
		case "chat":
			w.requestTerminalChat(s.ID, pane.ID, "", true)
		case "fork":
			w.showSession(s.ID)
			w.forkTerminalConversation(ipc.Control{SessionID: s.ID, TabID: tab.ID, PaneID: pane.ID})
		case "copy-id":
			w.sidebarCopy(conversationID)
		case "open-files", "open-git":
			w.selectConversationEntry(s.ID, entry)
			kind := model.FilesTab
			if key == "open-git" {
				kind = model.GitTab
			}
			w.openInspectionTab(kind, nil)
		case "copy-dir":
			w.sidebarCopy(directory)
		case "reveal":
			w.sidebarReveal(directory)
		case "openRemoteFiles":
			w.openSSHTabFiles(s, tab, "")
		case "appearance":
			w.openSSHAppearance(tab.HostID)
		case "close", "other":
			w.showSession(s.ID)
			if key == "close" {
				w.closeTab(tab.ID)
			} else {
				w.activateTabLocally(tab.ID)
				w.closeOtherTabs(tab.ID)
			}
		}
	}
}

func (w *Window) duplicateSidebarTab(s model.Session, tab model.Tab, pane *model.Pane, directory string) {
	w.showSession(s.ID)
	w.activateTabLocally(tab.ID)
	switch tab.Kind {
	case model.SSHTab:
		if pane != nil {
			w.setPane(pane.ID)
		}
		w.runSSHEntry("ssh-tab:" + tab.HostID)
	case model.ChatTab:
		conversation := w.state.Conversations[tab.ConversationID]
		w.call(ipc.Control{Op: "chatCreate", SessionID: s.ID, TabID: tab.ID,
			Chat: ipc.ChatRequest{AgentID: conversation.Key.AgentID, Trusted: conversation.Trusted, DeferTrust: true}}, func(result ipc.Result) {
			w.openDraftChat(result, "")
		})
	default:
		w.duplicateTab(s.ID, tab.ID)
	}
}

func (w *Window) sidebarPaneMenu(s model.Session, pane model.Pane) ([]ui.MenuItem, func(string)) {
	tab := s.TabForPane(pane.ID)
	items := []ui.MenuItem{
		{Key: "focus", Label: i18n.Text("sidebar.focus"), Icon: lucide.Focus},
		{Key: "rename", Label: i18n.Text("sidebar.rename"), Icon: lucide.Pencil},
		w.sidebarMaximizeItem(s.ID, tab.ID, pane.ID),
	}
	directory := pane.CurrentDir
	if directory == "" && tab.HostID == "" {
		directory = s.Dir
	}
	if directory != "" && w.manager != nil {
		items = append(items, ui.MenuItem{Key: "copy-dir", Label: i18n.Text("sidebar.copyWorkingDirectory"), Icon: lucide.Copy})
	}
	items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "close", Label: i18n.Text("sidebar.closePane"), Icon: lucide.X, Danger: true})
	return items, func(key string) {
		if key == "copy-dir" {
			w.sidebarCopy(directory)
			return
		}
		if key == "maximize" {
			w.toggleSidebarPaneMax(s.ID, tab.ID, pane.ID)
			return
		}
		w.showSession(s.ID)
		w.activateTabLocally(tab.ID)
		w.setPane(pane.ID)
		switch key {
		case "rename":
			w.renamePaneID, w.renamePaneName, w.renamePaneFocus = pane.ID, pane.Name, true
		case "close":
			w.closePane(pane.ID)
		}
	}
}

func (w *Window) sidebarMaximizeItem(session, tab, pane string) ui.MenuItem {
	item := ui.MenuItem{Key: "maximize", Label: i18n.Text("sidebar.maximizePane"), Icon: lucide.Maximize2, Shortcut: "⌘⇧↵"}
	if w.view.session == session && w.view.tab == tab && w.view.maximized == pane {
		item.Label, item.Icon = i18n.Text("sidebar.restorePane"), lucide.Minimize2
	}
	return item
}

func (w *Window) toggleSidebarPaneMax(session, tab, pane string) {
	restore := w.view.session == session && w.view.tab == tab && w.view.maximized == pane
	w.showSession(session)
	w.activateTabLocally(tab)
	w.setPane(pane)
	if restore {
		w.view.maximized = ""
	} else {
		w.view.maximized = pane
	}
}

// sidebarOpenItems offers the inspection tabs and SSH terminals that the tab
// bar's "+" menu provides, scoped to the right-clicked tab's directory.
func (w *Window) sidebarOpenItems(tab model.Tab) []ui.MenuItem {
	items := []ui.MenuItem{{Divider: true}}
	if w.client != nil && w.client.Welcome.Capabilities&ipc.TypedTabsV1 != 0 && (tab.HostID == "" || w.remoteToolsAvailable()) {
		items = append(items,
			ui.MenuItem{Key: "open-files", Label: i18n.Text("sidebar.openFilesTab"), Icon: lucide.Folder, Shortcut: "⌘⇧E"},
			ui.MenuItem{Key: "open-git", Label: i18n.Text("sidebar.openGitTab"), Icon: lucide.GitBranch, Shortcut: "⌘⇧G"})
	}
	var hosts []ui.MenuItem
	for _, host := range w.state.SSHHosts {
		if host.HasSSH() {
			hosts = append(hosts, ui.MenuItem{Key: "ssh:" + host.ID, Label: host.Name, Icon: lucide.Server})
		}
	}
	if len(hosts) > 0 {
		items = append(items, ui.MenuItem{Key: "ssh", Label: i18n.Text("sidebar.openSSHTerminal"), Icon: lucide.Server, Children: hosts})
	}
	if len(items) == 1 {
		return nil
	}
	return items
}
