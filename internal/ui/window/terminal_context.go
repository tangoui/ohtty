package window

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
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
	maxLabel, maxIcon := i18n.Text("sidebar.maximizePane"), icon.Fullscreen
	if state.maximized {
		maxLabel, maxIcon = i18n.Text("sidebar.restorePane"), icon.FullscreenExit
	}
	reveal := i18n.Text("sidebar.revealCurrentDirectoryInFileManager")
	if runtime.GOOS == "darwin" {
		reveal = i18n.Text("sidebar.revealCurrentDirectoryInFinder")
	}
	items := []ui.MenuItem{
		{Key: "copy", Label: i18n.Text("sidebar.copy"), Icon: lucide.Copy, Shortcut: "⌘C", Disabled: !state.selected},
		{Key: "paste", Label: i18n.Text("sidebar.paste"), Icon: lucide.ClipboardPaste, Shortcut: "⌘V", Disabled: !state.running || !state.connected},
		{Key: "select", Label: i18n.Text("sidebar.selectAll"), Icon: lucide.MousePointer2, Shortcut: "⌘A"},
		{Key: "find", Label: i18n.Text("sidebar.find"), Icon: lucide.Search, Shortcut: "⌘F"},
	}
	if state.link {
		items = append(items, ui.MenuItem{Key: "link", Label: i18n.Text("sidebar.openLink"), Icon: lucide.ExternalLink})
	}
	if state.path && state.files {
		items = append(items, ui.MenuItem{Key: "path", Label: i18n.Text("sidebar.showInFilesTab"), Icon: lucide.FolderSearch})
	}
	items = append(items,
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "split-right", Label: i18n.Text("sidebar.splitRight"), Icon: lucide.Columns2, Shortcut: "⌘D", Disabled: !state.connected || state.maximized},
		ui.MenuItem{Key: "split-down", Label: i18n.Text("sidebar.splitDown"), Icon: lucide.Rows2, Shortcut: "⌘⇧D", Disabled: !state.connected || state.maximized},
		ui.MenuItem{Key: "maximize", Label: maxLabel, Icon: maxIcon, Shortcut: "⌘⇧↵", Disabled: !state.multiple},
		ui.MenuItem{Key: "tab", Label: i18n.Text("sidebar.openInNewTab"), Icon: lucide.Plus, Shortcut: "⌘T", Disabled: !state.connected},
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "title", Label: i18n.Text("sidebar.setTitle"), Icon: lucide.Pencil, Disabled: !state.connected, Children: []ui.MenuItem{
			{Key: "title-tab", Label: i18n.Text("sidebar.tabTitle"), Icon: lucide.PanelTop},
			{Key: "title-pane", Label: i18n.Text("sidebar.paneTitle"), Icon: lucide.Terminal},
		}},
		ui.MenuItem{Key: "directory", Label: i18n.Text("sidebar.copyCurrentDirectoryPath"), Icon: lucide.Copy},
		ui.MenuItem{Key: "files", Label: i18n.Text("sidebar.openCurrentDirectoryInFilesTab"), Icon: lucide.Folder, Disabled: !state.files},
		ui.MenuItem{Key: "reveal", Label: reveal, Icon: lucide.FolderOpen, Disabled: !state.connected},
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "session-id", Label: i18n.Text("sidebar.copySessionID"), Icon: lucide.Copy},
		ui.MenuItem{Key: "tab-id", Label: i18n.Text("sidebar.copyTabID"), Icon: lucide.Copy},
		ui.MenuItem{Key: "pane-id", Label: i18n.Text("sidebar.copyPaneID"), Icon: lucide.Copy},
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "clear", Label: i18n.Text("sidebar.clearScreen"), Icon: lucide.Eraser, Disabled: !state.display},
		ui.MenuItem{Key: "reset", Label: i18n.Text("sidebar.resetTerminal"), Icon: lucide.RotateCcw, Disabled: !state.display},
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "close", Label: i18n.Text("sidebar.closePane"), Icon: lucide.X, Shortcut: "⌘W", Danger: true, Disabled: !state.connected})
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
					items[i] = localizedRemoteFilesEntry()
				}
			}
		}
	}
	if !isSSH && w.canHandoffChat() && (terminalChatEligible(tab, &pane) || terminalChatRestriction(pane) != "") {
		items = append(items, w.terminalChatMenuItem(*s, pane, "chat-handoff", i18n.Text("sidebar.continueInChat"), "⌘⇧J"))
	}
	if w.canHandoffChat() {
		items = append(items, ui.MenuItem{Key: "chat-context", Label: i18n.Text("sidebar.sendToAI"), Icon: lucide.MessageCircle},
			ui.MenuItem{Key: "copy-chat-context", Label: i18n.Text("sidebar.copyContext"), Icon: lucide.Copy})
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
				w.reportProblem(i18n.Text("sidebar.waitingForConversationID"))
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
				if value != "" {
					widget.Paste(value)
				} else {
					w.pasteClipboardFiles(id, widget)
				}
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
		button(lucide.Columns2, i18n.Text("sidebar.splitHorizontally"), disabled, func() { w.setPane(id); w.split(model.Across) })
		button(lucide.Rows2, i18n.Text("sidebar.splitVertically"), disabled, func() { w.setPane(id); w.split(model.Down) })
		if w.view.maximized == "" {
			button(icon.Fullscreen, i18n.Text("sidebar.maximize"), !multiple, func() { w.setPane(id); w.view.toggleMax() })
		} else {
			button(icon.FullscreenExit, i18n.Text("sidebar.restore"), false, w.view.toggleMax)
		}
		button(lucide.X, i18n.Text("sidebar.closePane"), w.client == nil || w.busy, func() { w.closePane(id) })
	}, opts...).Bg(workspaceCard(c.Theme)).Radius(5)
}
