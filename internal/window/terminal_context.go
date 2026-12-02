package window

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/terminal"
)

type terminalMenuState struct {
	selected, link, path                                    bool
	running, connected, multiple, maximized, files, display bool
}

func terminalMenuItems(state terminalMenuState) []ui.MenuItem {
	maxLabel, maxIcon := "最大化分屏", icon.Fullscreen
	if state.maximized {
		maxLabel, maxIcon = "还原分屏", icon.FullscreenExit
	}
	reveal := "在文件管理器中显示当前目录"
	if runtime.GOOS == "darwin" {
		reveal = "在 Finder 中显示当前目录"
	}
	items := []ui.MenuItem{
		{Key: "copy", Label: "复制", Icon: lucide.Copy, Shortcut: "⌘C", Disabled: !state.selected},
		{Key: "paste", Label: "粘贴", Icon: lucide.ClipboardPaste, Shortcut: "⌘V", Disabled: !state.running || !state.connected},
		{Key: "select", Label: "全选", Icon: lucide.MousePointer2, Shortcut: "⌘A"},
		{Key: "find", Label: "查找…", Icon: lucide.Search, Shortcut: "⌘F"},
	}
	if state.link {
		items = append(items, ui.MenuItem{Key: "link", Label: "打开链接", Icon: lucide.ExternalLink})
	}
	if state.path && state.files {
		items = append(items, ui.MenuItem{Key: "path", Label: "在文件标签页中定位", Icon: lucide.FolderSearch})
	}
	items = append(items,
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "split-right", Label: "向右拆分终端", Icon: lucide.Columns2, Shortcut: "⌘D", Disabled: !state.connected || state.maximized},
		ui.MenuItem{Key: "split-down", Label: "向下拆分终端", Icon: lucide.Rows2, Shortcut: "⌘⇧D", Disabled: !state.connected || state.maximized},
		ui.MenuItem{Key: "maximize", Label: maxLabel, Icon: maxIcon, Shortcut: "⌘⇧↵", Disabled: !state.multiple},
		ui.MenuItem{Key: "tab", Label: "在新标签页中打开", Icon: lucide.Plus, Shortcut: "⌘T", Disabled: !state.connected},
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "title", Label: "设置标题…", Icon: lucide.Pencil, Disabled: !state.connected, Children: []ui.MenuItem{
			{Key: "title-tab", Label: "标签页标题", Icon: lucide.PanelTop},
			{Key: "title-pane", Label: "分屏标题", Icon: lucide.Terminal},
		}},
		ui.MenuItem{Key: "directory", Label: "复制当前目录路径", Icon: lucide.Copy},
		ui.MenuItem{Key: "files", Label: "在文件标签页中打开当前目录", Icon: lucide.Folder, Disabled: !state.files},
		ui.MenuItem{Key: "reveal", Label: reveal, Icon: lucide.FolderOpen, Disabled: !state.connected},
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "session-id", Label: "复制会话 ID", Icon: lucide.Copy},
		ui.MenuItem{Key: "tab-id", Label: "复制标签页 ID", Icon: lucide.Copy},
		ui.MenuItem{Key: "pane-id", Label: "复制分屏 ID", Icon: lucide.Copy},
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "clear", Label: "清屏", Icon: lucide.Eraser, Disabled: !state.display},
		ui.MenuItem{Key: "reset", Label: "重置终端", Icon: lucide.RotateCcw, Disabled: !state.display},
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "close", Label: "关闭分屏", Icon: lucide.X, Shortcut: "⌘W", Danger: true, Disabled: !state.connected})
	return items
}

func terminalMenuSelection(text, directory, home string) (link, relative string) {
	value := strings.TrimSpace(text)
	if value == "" || strings.ContainsAny(value, "\x00\r\n\t") {
		return "", ""
	}
	if parsed, err := url.Parse(value); err == nil && shell.Allowed(value) &&
		((parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" || parsed.Scheme == "mailto") {
		return value, ""
	}
	if strings.HasPrefix(value, "~/") && home != "" {
		value = filepath.Join(home, value[2:])
	}
	if filepath.IsAbs(value) {
		r, err := filepath.Rel(directory, value)
		if err != nil {
			return "", ""
		}
		value = r
	} else if !strings.ContainsAny(value, "/\\") && filepath.Ext(value) == "" {
		return "", ""
	}
	for part := range strings.SplitSeq(filepath.ToSlash(value), "/") {
		if part == ".." {
			return "", ""
		}
	}
	if filepath.IsLocal(value) {
		return "", filepath.ToSlash(filepath.Clean(value))
	}
	return "", ""
}

func (w *Window) terminalContextMenu(c *ui.Context, id string, widget *terminal.ViewW) {
	box := widget.Box()
	point, open := c.ContextMenuFor(box.ID())
	if w.terminalMenuRequest == id {
		r := box.Rect()
		point, open = geom.Pt(r.X+8, r.Y+8), true
		w.terminalMenuRequest = ""
	}
	if !open {
		return
	}
	s := w.state.Session(w.view.session)
	tab := w.currentTab(s)
	if s == nil || tab == nil || s.Pane(id) == nil {
		return
	}
	pane := *s.Pane(id)
	directory := s.Dir
	isSSH := tab.Kind == model.SSHTab
	if isSSH || !pane.CurrentDirRemote && filepath.IsAbs(pane.CurrentDir) {
		directory = pane.CurrentDir
	}
	selected := widget.SelectedText()
	link, relative := terminalMenuSelection(selected, directory, w.home)
	connected := w.client != nil && !w.busy
	var caps uint64
	if w.client != nil {
		caps = w.client.Welcome.Capabilities
	}
	items := terminalMenuItems(terminalMenuState{
		selected: selected != "", link: link != "", path: relative != "", running: pane.Status == model.Running,
		connected: connected, multiple: len(tab.Panes) > 1, maximized: w.view.maximized != "",
		files: connected && !isSSH && caps&ipc.TypedTabsV1 != 0, display: connected && caps&ipc.TerminalDisplayV1 != 0,
	})
	if isSSH {
		for i := range items {
			switch items[i].Key {
			case "reveal":
				items[i].Disabled = true
			case "files":
				if caps&ipc.RemoteToolsV1 != 0 {
					items[i] = remoteFilesEntry
				}
			}
		}
	}
	if !isSSH && w.canHandoffChat() && (terminalChatEligible(tab, &pane) || terminalChatRestriction(pane) != "") {
		items = append(items, w.terminalChatMenuItem(*s, pane, "chat-handoff", "在聊天中继续", "⌘⇧J"))
	}
	if w.canHandoffChat() {
		items = append(items, ui.MenuItem{Key: "chat-context", Label: "交给 AI", Icon: lucide.MessageCircle},
			ui.MenuItem{Key: "copy-chat-context", Label: "复制上下文", Icon: lucide.Copy})
	}
	contextMenuAtWith(c, box.ID(), point, items, func(action string) {
		if w.view.session != s.ID || w.view.tab != tab.ID || w.terms[id] == nil {
			return
		}
		write := func(value string) { w.fileActionError(clipboard.WriteText(w.manager.app, value)) }
		switch action {
		case "openRemoteFiles":
			w.openSSHTabFiles(*s, *tab, id)
		case "chat-context", "copy-chat-context":
			if action == "chat-context" && terminalChatEligible(tab, &pane) && (pane.Status != model.Running || isChatAgentPane(&pane)) {
				w.confirmTerminalHandoff(id)
				return
			}
			if action == "chat-context" && !isSSH && isChatAgentPane(&pane) {
				w.reportProblem("等待终端中的 Agent 提供可续接的对话 ID")
				w.invalidate()
				return
			}
			source := w.tabTitle(*s, *tab)
			if text, ok := w.terminalContextQuote(id, source, selected); ok {
				if action == "copy-chat-context" {
					write(text)
				} else {
					w.openChatContext("", id, directory, "", text)
				}
			} else if action == "chat-context" {
				w.openChatContext("", id, directory, "", "")
			}
		case "chat-handoff":
			w.requestTerminalChat(s.ID, id, "", true)
		case "copy":
			write(selected)
		case "paste":
			value, err := clipboard.ReadText(w.manager.app)
			if err == nil {
				w.setPane(id)
				widget.Paste(value)
			}
			w.fileActionError(err)
		case "select":
			widget.SelectAll()
		case "find":
			w.setPane(id)
			w.terms[id].find, w.terms[id].findFocus = true, true
		case "link":
			w.fileActionError(shell.OpenURL(w.manager.app, link))
		case "path", "files":
			w.setPane(id)
			w.openInspectionTab(model.FilesTab, []byte(relativeForAction(action, relative)))
		case "split-right":
			w.setPane(id)
			w.split(model.Across)
		case "split-down":
			w.setPane(id)
			w.split(model.Down)
		case "maximize":
			w.setPane(id)
			w.view.toggleMax()
		case "tab":
			w.setPane(id)
			if isSSH {
				w.runSSHEntry("ssh-tab:" + tab.HostID)
			} else {
				w.createTab(model.Command{Kind: model.Shell})
			}
		case "title-tab":
			w.renameTabID, w.renameTabName, w.renameTabFocus = tab.ID, w.tabTitle(*s, *tab), true
		case "title-pane":
			w.renamePaneID, w.renamePaneName, w.renamePaneFocus = pane.ID, pane.Name, true
		case "directory":
			write(directory)
		case "reveal":
			w.requestInspection("terminal:reveal", ipc.Control{Op: "resolveFilePath", PaneID: id, Inspect: ipc.InspectionRequest{Path: []byte(".")}}, func(reply inspectionReply) {
				if reply.err != nil {
					w.fileActionError(reply.err)
				} else if reply.data.Path != nil {
					w.fileActionError(shell.RevealPath(w.manager.app, string(reply.data.Path.Absolute)))
				}
			})
		case "session-id", "tab-id", "pane-id":
			write(terminalIdentifier(action, s.ID, tab.ID, id))
		case "clear", "reset":
			op := "clearTerminal"
			if action == "reset" {
				op = "resetTerminal"
			}
			widget.Clear()
			w.call(ipc.Control{Op: op, SessionID: s.ID, PaneID: id}, nil)
		case "close":
			w.closePane(id)
		}
	}, ui.ContextMenuOptions{Width: 288, NoAutoSelect: true})
}

func relativeForAction(action, relative string) string {
	if action == "path" {
		return relative
	}
	return ""
}

func terminalIdentifier(action, session, tab, pane string) string {
	switch action {
	case "session-id":
		return session
	case "tab-id":
		return tab
	case "pane-id":
		return pane
	}
	return ""
}

func (w *Window) terminalPaneTools(c *ui.Context, id string, multiple bool, opts ...layout.Option) {
	ui.Row(c, func() {
		disabled := w.client == nil || w.busy || w.view.maximized != ""
		button := func(glyph *icon.Icon, label string, unavailable bool, run func()) {
			ui.Disabled(c, unavailable, func() {
				if ui.IconButton(c, glyph, label).Size(22, 13).Color(c.Theme.TextSecondary).Clicked() {
					run()
				}
			})
		}
		button(lucide.Columns2, "左右分", disabled, func() { w.setPane(id); w.split(model.Across) })
		button(lucide.Rows2, "上下分", disabled, func() { w.setPane(id); w.split(model.Down) })
		if w.view.maximized == "" {
			button(icon.Fullscreen, "最大化", !multiple, func() { w.setPane(id); w.view.toggleMax() })
		} else {
			button(icon.FullscreenExit, "还原", false, w.view.toggleMax)
		}
		button(lucide.X, "关闭分屏", w.client == nil || w.busy, func() { w.closePane(id) })
	}, opts...).Bg(workspaceCard(c.Theme)).Radius(5)
}
