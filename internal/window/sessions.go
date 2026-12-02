package window

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) sessionActions(s model.Session) []ui.MenuItem {
	groups := make([]ui.MenuItem, 0, len(w.state.Groups)+3)
	for _, group := range w.state.Groups {
		if group.ID != s.GroupID {
			groups = append(groups, ui.MenuItem{Key: "group:" + group.ID, Label: group.Name})
		}
	}
	if s.GroupID != "" && s.GroupID != model.Ungrouped {
		groups = append(groups, ui.MenuItem{Key: "group:" + model.Ungrouped, Label: "未分组"})
	}
	if len(groups) > 0 {
		groups = append(groups, ui.MenuItem{Divider: true})
	}
	groups = append(groups, ui.MenuItem{Key: "newGroup", Label: "新建分组…", Icon: lucide.FolderPlus})
	newTab := []ui.MenuItem{{Key: "newShell", Label: "Shell", Icon: lucide.Terminal}}
	host := w.sessionSSHHost(s)
	if w.agentToolsSupported() && (host == "" || w.remoteToolsAvailable()) {
		newTab = append(newTab, ui.MenuItem{Key: "newPicker", Label: "选择 Shell 或 Agent…", Icon: lucide.List})
	}
	items := []ui.MenuItem{
		{Key: "newTab", Label: "新建标签", Icon: lucide.Plus, Children: newTab},
		{Key: "rename", Label: "重命名", Icon: lucide.Pencil},
		{Key: "group", Label: "移到分组", Icon: lucide.FolderInput, Children: groups},
	}
	if !automaticSessionName(s) {
		items = append(items, ui.MenuItem{Key: "resetName", Label: "恢复自动名称", Icon: lucide.RotateCcw})
	}
	if w.sessionAppearance(s).attention {
		items = append(items, ui.MenuItem{Key: "read", Label: "标记为已读", Icon: lucide.Check})
	}
	items = append(items, ui.MenuItem{Divider: true})
	if host == "" {
		if filepath.IsAbs(s.Dir) && w.manager != nil {
			items = append(items,
				ui.MenuItem{Key: "reveal", Label: sidebarRevealLabel(), Icon: lucide.FolderOpen},
				ui.MenuItem{Key: "copy", Label: "复制路径", Icon: lucide.Copy})
		}
		if w.client != nil && w.client.Welcome.Capabilities&ipc.TypedTabsV1 != 0 {
			items = append(items,
				ui.MenuItem{Key: "files", Label: "打开文件标签", Icon: lucide.Folder, Shortcut: "⌘⇧E"},
				ui.MenuItem{Key: "git", Label: "打开 Git 标签", Icon: lucide.GitBranch, Shortcut: "⌘⇧G"})
		}
	} else if profile := w.state.SSHHost(host); profile != nil {
		if w.remoteToolsAvailable() && profile.TransferConfig().Enabled {
			items = append(items, remoteFilesEntry)
		}
		items = append(items, ui.MenuItem{Key: "hostAppearance", Label: "主机外观…", Icon: lucide.Palette})
	}
	items = append(items,
		ui.MenuItem{Key: "directory", Label: "更改会话目录", Icon: lucide.FolderCog},
		ui.MenuItem{Key: "new", Label: "在此目录新建会话", Icon: lucide.Plus})
	if tab := s.Tab(s.ActiveTab); tab != nil && tab.IsTerminal() && len(tab.Panes) != 0 &&
		!slices.ContainsFunc(tab.Panes, func(p model.Pane) bool { return p.Command.Kind == model.ToolOperation }) {
		items = append(items, ui.MenuItem{Key: "split", Label: "在此目录新建分屏", Icon: lucide.Columns2})
	}
	if sidebarHasChildren(s) {
		fold := ui.MenuItem{Key: "fold", Label: "展开", Icon: lucide.ChevronsDown}
		if w.sessionExpanded(s.ID) {
			fold.Label, fold.Icon = "折叠", lucide.ChevronsUp
		}
		items = append(items, fold)
	}
	items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "close", Label: "关闭会话", Icon: lucide.X, Danger: true})
	return items
}

func (w *Window) sessionAction(s model.Session, key string) {
	if id, ok := strings.CutPrefix(key, "group:"); ok {
		w.call(ipc.Control{Op: "moveSession", SessionID: s.ID, GroupID: id}, nil)
		return
	}
	switch key {
	case "newShell", "newPicker":
		w.showSession(s.ID)
		scope := pickerScope{Session: s.ID, Directory: s.Dir, Host: "local"}
		if tab := sshSessionTab(s); tab != nil {
			w.activateTabLocally(tab.ID)
			scope = w.tabPickerScope()
		}
		if key == "newPicker" {
			w.openAgentPicker(scope)
		} else {
			w.openDefaultShellTab(scope)
		}
	case "files", "git":
		w.showSession(s.ID)
		kind := model.FilesTab
		if key == "git" {
			kind = model.GitTab
		}
		w.openInspectionTabIn(kind, nil, true)
	case "fold":
		w.toggleSessionTree(s.ID)
	case "reveal":
		w.sidebarReveal(s.Dir)
	case "openRemoteFiles":
		if tab := sshSessionTab(s); tab != nil {
			w.openSSHTabFiles(s, *tab, "")
		}
	case "hostAppearance":
		w.openSSHAppearance(w.sessionSSHHost(s))
	case "newGroup":
		w.groupCreateOpen, w.groupCreateFor = true, s.ID
	case "rename":
		if w.sidebarCollapsed {
			w.toggleSidebar()
			w.locateSession = s.ID
		}
		w.renameID, w.renameName, w.renameFocus = s.ID, w.sessionTitle(s), true
	case "resetName":
		w.call(ipc.Control{Op: "resetSessionName", SessionID: s.ID}, nil)
	case "read":
		w.readSidebarAttention(s.AllPanes())
	case "directory":
		if w.sidebarCollapsed {
			w.toggleSidebar()
			w.locateSession = s.ID
		}
		w.dirEditID, w.dirEditValue, w.dirEditFocus = s.ID, homePath(w.home, s.Dir), true
	case "new":
		w.openCreateAt(s.Dir)
	case "split":
		if tab := s.Tab(s.ActiveTab); tab != nil {
			leaves := tab.Root.Leaves()
			if len(leaves) > 0 {
				w.call(ipc.Control{Op: "split", SessionID: s.ID, PaneID: leaves[0], Direction: model.Across}, func(r ipc.Result) {
					w.showSession(s.ID)
					w.showPane(r.PaneID)
				})
			}
		}
	case "copy":
		w.sidebarCopy(s.Dir)
	case "close":
		w.closeSession, w.closeID = true, s.ID
	}
}

func (w *Window) readSidebarAttention(panes []model.Pane) {
	for i, pane := range panes {
		if event := w.attention.Latest[pane.ID]; event.Unread {
			w.call(ipc.Control{Op: "attentionRead", PaneID: pane.ID, Sequence: event.Sequence}, func(ipc.Result) {
				w.readSidebarAttention(panes[i+1:])
			})
			return
		}
	}
}

func (w *Window) sessionDirectoryInput(c *ui.Context, session model.Session) {
	field := ui.Input(c, &w.dirEditValue).A11yLabel("会话目录").Layout(layout.Fill(), layout.MinW(0))
	if w.dirEditFocus {
		field.Focus()
		w.dirEditFocus = false
	}
	if field.Submitted() {
		dir := strings.TrimSpace(w.dirEditValue)
		if dir == "~" {
			dir = w.home
		} else if rest, ok := strings.CutPrefix(dir, "~/"); ok && w.home != "" {
			dir = filepath.Join(w.home, rest)
		}
		w.call(ipc.Control{Op: "setSessionDir", SessionID: session.ID, Dir: dir}, func(ipc.Result) { w.dirEditID = "" })
	}
	for _, key := range c.KeysFor(field.ID()) {
		if key.Down && key.Key == input.KeyEscape {
			w.dirEditID = ""
		}
	}
}

func (w *Window) renameInput(c *ui.Context, session model.Session) {
	field := ui.Input(c, &w.renameName).A11yLabel("会话名称").Layout(layout.Fill(), layout.MinW(0))
	if w.renameFocus {
		field.Focus()
		w.renameFocus = false
	}
	if field.Submitted() {
		name := strings.TrimSpace(w.renameName)
		if name != "" {
			w.call(ipc.Control{Op: "renameSession", SessionID: session.ID, Name: name}, func(ipc.Result) { w.renameID = "" })
		}
	}
	for _, k := range c.KeysFor(field.ID()) {
		if k.Down && k.Key == input.KeyEscape {
			w.renameID = ""
		}
	}
}

func (w *Window) sessionMenuButton(c *ui.Context, s model.Session) {
	choice := dismissibleDropdown(c, ui.Dropdown(c, w.sessionActions(s)).Trigger(ui.TriggerClick), func() {
		ui.IconButton(c, icon.More, "会话操作").Size(20, 14)
	}).Clicked()
	if choice != "" {
		w.sessionAction(s, choice)
	}
}

func (w *Window) closeSessionModal(c *ui.Context) {
	m := adaptiveModal(c, &w.closeSession, "关闭会话？", confirmWidth).OkText("关闭").CancelText("取消").Danger()
	scrollModalBody(c, m, true, func() {
		message := "关闭会话将关闭其中的所有标签。"
		if session := w.state.Session(w.closeID); session != nil && slices.ContainsFunc(session.AllPanes(), func(p model.Pane) bool { return p.Status == model.Running }) {
			message = "关闭会话将关闭所有标签，并结束其中正在运行的进程。"
		}
		ui.Text(c, message)
	})
	if m.Ok() {
		w.requestCloseSession(w.closeID)
		w.closeSession = false
	}
}

func (w *Window) requestCloseSession(id string) {
	w.call(ipc.Control{Op: "closeSession", SessionID: id}, nil)
}
