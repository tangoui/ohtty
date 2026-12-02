package window

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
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
		return "在 Finder 中显示"
	}
	return "在文件管理器中显示"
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
		{Key: "open", Label: "打开", Icon: lucide.ArrowUpRight},
		{Key: "rename", Label: "重命名", Icon: lucide.Pencil},
	}
	chat := w.state.Conversations[tab.ConversationID]
	if tab.Kind == model.ChatTab && chat.CWD != "" {
		directory = chat.CWD
	}
	if paneRow {
		items[0].Label, items[0].Icon = "聚焦", lucide.Focus
		items = append(items, w.sidebarMaximizeItem(s.ID, tab.ID, pane.ID))
	}
	if !tool && !pending && !paneRow && (tab.Kind != model.ChatTab || w.chatPickerCapable(chat.Key.AgentID)) {
		items = append(items, ui.MenuItem{Key: "duplicate", Label: "复制标签", Icon: lucide.CopyPlus})
	}
	if !tool && !pending && pane != nil && !pane.ChatOpen && tab.IsTerminal() &&
		(w.view.session != s.ID || w.view.tab != tab.ID || w.view.maximized == "") {
		items = append(items,
			ui.MenuItem{Key: "split-right", Label: "向右拆分终端", Icon: lucide.Columns2, Shortcut: "⌘D"},
			ui.MenuItem{Key: "split-down", Label: "向下拆分终端", Icon: lucide.Rows2, Shortcut: "⌘⇧D"})
	}
	if tool && pane.CanRerunToolOperation() && w.agentToolsSupported() && !w.agentTools.pending &&
		(tab.Kind != model.SSHTab || w.remoteToolsAvailable()) {
		items = append(items, ui.MenuItem{Key: "retry", Label: "重新运行", Icon: lucide.RotateCw})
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
		current := entry.shape()
		for _, item := range w.conversationMenuItems(s, entry) {
			switch item.Key {
			case "terminal", "chat":
				if item.Disabled || !w.canHandoffChat() || item.Key == "terminal" && current == "终端" || item.Key == "chat" && current == "聊天" {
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
			if item := w.terminalChatMenuItem(s, *pane, "chat", "在聊天中继续", "⌘⇧J"); !item.Disabled {
				actions = append(actions, item)
			}
		}
		provider := paneConversationProvider(*pane)
		if w.canHandoffChat() && agent.ValidSessionID(provider, pane.AgentID) && agent.SessionSupportFor(provider).Fork == agent.Supported {
			actions = append(actions, ui.MenuItem{Key: "fork", Label: "分叉对话", Icon: lucide.GitFork})
		}
	}
	if conversationID != "" && w.manager != nil {
		actions = append(actions, ui.MenuItem{Key: "copy-id", Label: "复制对话 ID", Icon: lucide.Copy})
	}
	if len(actions) != 0 {
		items = append(items, ui.MenuItem{Divider: true})
		items = append(items, actions...)
	}
	if directory != "" && w.manager != nil {
		items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "copy-dir", Label: "复制工作目录", Icon: lucide.Copy})
		if local && filepath.IsAbs(directory) {
			items = append(items, ui.MenuItem{Key: "reveal", Label: sidebarRevealLabel(), Icon: lucide.FolderOpen})
		}
	}
	if tab.HostID != "" {
		if host := w.state.SSHHost(tab.HostID); host != nil {
			if tab.Kind == model.SSHTab && w.remoteToolsAvailable() && host.TransferConfig().Enabled {
				items = append(items, remoteFilesEntry)
			}
			items = append(items, ui.MenuItem{Key: "appearance", Label: "主机外观…", Icon: lucide.Palette})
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
			items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "move", Label: "移到其他会话", Icon: lucide.FolderInput, Children: destinations})
		}
	}
	if !pending {
		label := "关闭标签"
		if tool && pane.Status != model.Running {
			label = "关闭"
		} else if paneRow {
			label = "关闭分屏"
		}
		items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "close", Label: label, Icon: lucide.X, Danger: true})
		if !paneRow && len(w.conversationEntries(s)) > 1 {
			items = append(items, ui.MenuItem{Key: "other", Label: "关闭其他标签", Icon: lucide.X, Danger: true})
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
		{Key: "focus", Label: "聚焦", Icon: lucide.Focus},
		{Key: "rename", Label: "重命名", Icon: lucide.Pencil},
		w.sidebarMaximizeItem(s.ID, tab.ID, pane.ID),
	}
	directory := pane.CurrentDir
	if directory == "" && tab.HostID == "" {
		directory = s.Dir
	}
	if directory != "" && w.manager != nil {
		items = append(items, ui.MenuItem{Key: "copy-dir", Label: "复制工作目录", Icon: lucide.Copy})
	}
	items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "close", Label: "关闭分屏", Icon: lucide.X, Danger: true})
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
	item := ui.MenuItem{Key: "maximize", Label: "最大化分屏", Icon: lucide.Maximize2, Shortcut: "⌘⇧↵"}
	if w.view.session == session && w.view.tab == tab && w.view.maximized == pane {
		item.Label, item.Icon = "还原分屏", lucide.Minimize2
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
