package window

import (
	"strings"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) sessionActions(s model.Session) []ui.MenuItem {
	return []ui.MenuItem{
		{Key: "rename", Label: "重命名"},
		{Key: "split", Label: "在此目录新建分屏"},
		{Key: "new", Label: "在此目录新建会话"},
		{Key: "copy", Label: "复制路径"},
		{Key: "close", Label: "关闭会话", Danger: true},
	}
}

func (w *Window) sessionAction(s model.Session, key string) {
	switch key {
	case "rename":
		w.renameID, w.renameName, w.renameFocus = s.ID, s.Name, true
	case "split":
		id := s.Root.Leaves()[0]
		w.call(ipc.Control{Op: "split", SessionID: s.ID, PaneID: id, Direction: model.Across}, func(r ipc.Result) { w.showSession(s.ID); w.setPane(r.PaneID) })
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
	choice := ui.Dropdown(c, w.sessionActions(s)).Trigger(ui.TriggerClick).Body(func() {
		ui.IconButton(c, icon.More, "会话操作").Size(20, 14)
	}).Clicked()
	if choice != "" {
		w.sessionAction(s, choice)
	}
}

func (w *Window) closeSessionModal(c *ui.Context) {
	m := ui.Modal(c, &w.closeSession, "关闭会话？").OkText("关闭").CancelText("取消")
	m.Body(func() { ui.Text(c, "该会话中仍有终端在运行。关闭会话会结束这些进程。") })
	if m.Ok() {
		w.requestCloseSession(w.closeID)
		w.closeSession = false
	}
}

func (w *Window) requestCloseSession(id string) {
	w.call(ipc.Control{Op: "closeSession", SessionID: id}, nil)
}
