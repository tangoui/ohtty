package window

import (
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) sessionActions(s model.Session) []ui.MenuItem {
	groups := make([]ui.MenuItem, 0, len(w.state.Groups)+3)
	for _, group := range w.state.Groups {
		groups = append(groups, ui.MenuItem{Key: "group:" + group.ID, Label: group.Name, Disabled: s.GroupID == group.ID})
	}
	groups = append(groups, ui.MenuItem{Key: "group:" + model.Ungrouped, Label: "未分组"}, ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "newGroup", Label: "新建分组…"})
	items := []ui.MenuItem{
		{Key: "rename", Label: "重命名"},
		{Key: "resetName", Label: "恢复自动名称", Disabled: automaticSessionName(s)},
		{Key: "read", Label: "标记为已读", Disabled: !w.sessionAppearance(s).attention},
		{Key: "directory", Label: "更改会话目录"},
		{Key: "split", Label: "在此目录新建分屏"},
		{Key: "new", Label: "在此目录新建会话"},
		{Key: "copy", Label: "复制路径"},
		{Key: "group", Label: "移到分组", Children: groups},
		{Key: "close", Label: "关闭会话", Danger: true},
	}
	if w.sessionSSHHost(s) != "" {
		items = append([]ui.MenuItem{{Key: "hostAppearance", Label: "主机外观…"}}, items...)
	}
	if sshSessionTab(s) != nil && w.remoteToolsAvailable() {
		items = append([]ui.MenuItem{remoteFilesEntry}, items...)
	}
	return items
}

func (w *Window) sessionAction(s model.Session, key string) {
	if id, ok := strings.CutPrefix(key, "group:"); ok {
		w.call(ipc.Control{Op: "moveSession", SessionID: s.ID, GroupID: id}, nil)
		return
	}
	switch key {
	case "openRemoteFiles":
		if tab := sshSessionTab(s); tab != nil {
			w.openSSHTabFiles(s, *tab, "")
		}
	case "hostAppearance":
		w.openSSHAppearance(w.sessionSSHHost(s))
	case "newGroup":
		w.groupCreateOpen, w.groupCreateFor = true, s.ID
	case "rename":
		w.renameID, w.renameName, w.renameFocus = s.ID, w.sessionTitle(s), true
	case "resetName":
		w.call(ipc.Control{Op: "resetSessionName", SessionID: s.ID}, nil)
	case "read":
		w.readSidebarAttention(s.AllPanes())
	case "directory":
		w.dirEditID, w.dirEditValue, w.dirEditFocus = s.ID, homePath(w.home, s.Dir), true
	case "split":
		root := s.Root
		if tab := s.Tab(s.ActiveTab); tab != nil {
			root = tab.Root
		}
		leaves := root.Leaves()
		if len(leaves) > 0 {
			w.call(ipc.Control{Op: "split", SessionID: s.ID, PaneID: leaves[0], Direction: model.Across}, func(r ipc.Result) { w.showSession(s.ID); w.showPane(r.PaneID) })
		}
	case "new":
		w.openCreateAt(s.Dir)
	case "copy":
		if w.manager != nil {
			_ = clipboard.WriteText(w.manager.app, s.Dir)
		}
	case "close":
		if s.Status() == model.Running {
			w.closeSession = true
			w.closeID = s.ID
		} else {
			w.requestCloseSession(s.ID)
		}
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
	m := adaptiveModal(c, &w.closeSession, "关闭会话？", confirmWidth).OkText("关闭").CancelText("取消")
	scrollModalBody(c, m, true, func() { ui.Text(c, "该会话中仍有终端在运行。关闭会话会结束这些进程。") })
	if m.Ok() {
		w.requestCloseSession(w.closeID)
		w.closeSession = false
	}
}

func (w *Window) requestCloseSession(id string) {
	w.call(ipc.Control{Op: "closeSession", SessionID: id}, nil)
}
