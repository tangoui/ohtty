package window

import (
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

var remoteFilesEntry = ui.MenuItem{Key: "openRemoteFiles", Label: "打开远程文件", Icon: lucide.FolderOpen}

func sshSessionTab(session model.Session) *model.Tab {
	if tab := session.Tab(session.ActiveTab); tab != nil && tab.Kind == model.SSHTab {
		return tab
	}
	for _, tab := range session.Tabs {
		if tab.Kind == model.SSHTab {
			return &tab
		}
	}
	return nil
}

func (w *Window) fileTransferEnabled(id string) bool {
	host := w.state.SSHHost(id)
	if host == nil {
		w.reportProblem("主机不存在")
		return false
	}
	if !host.TransferConfig().Enabled {
		w.reportProblem("文件传输未启用，请先编辑主机连接配置")
		return false
	}
	return true
}

func (w *Window) openHostFileTab(session, tab, pane, host string) {
	w.requestInspection("tabs:remote", ipc.Control{
		Op: "openRemoteTab", TabKind: model.SFTPTab, SessionID: session, TabID: tab, PaneID: pane, SSHHost: model.SSHHost{ID: host},
	}, func(reply inspectionReply) {
		if reply.err != nil {
			w.reportProblem(reply.err.Error())
			return
		}
		if reply.state != nil {
			w.update(*reply.state)
		}
		if reply.sessionID != w.view.session {
			w.showSession(reply.sessionID)
		}
		w.activateTabLocally(reply.tabID)
	})
}

func (w *Window) openSSHTabFiles(session model.Session, tab model.Tab, pane string) {
	if !w.fileTransferEnabled(tab.HostID) {
		return
	}
	if pane == "" && w.view.session == session.ID && w.view.tab == tab.ID {
		pane = w.view.pane
	}
	w.openHostFileTab(session.ID, tab.ID, pane, tab.HostID)
}

func (w *Window) sshFileMenu(c *ui.Context, s model.Session, tab model.Tab, title string, shape bool) bool {
	action := dismissibleDropdown(c, ui.Dropdown(c, []ui.MenuItem{remoteFilesEntry}).Trigger(ui.TriggerClick), func() {
		if shape {
			ui.Button(c, "终端").Small().Icon(lucide.ChevronDown).
				A11yLabel(title+" · 终端形态菜单").Layout(layout.H(20), layout.Shrink(0))
		} else {
			ui.IconButton(c, lucide.Ellipsis, "标签页操作 "+title).Size(20, 14)
		}
	}).Clicked()
	if action == remoteFilesEntry.Key {
		w.openSSHTabFiles(s, tab, "")
	}
	return action != ""
}
