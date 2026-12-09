package window

import (
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
)

var remoteFilesEntry = ui.MenuItem{Key: "openRemoteFiles", Icon: lucide.FolderOpen}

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
		w.reportProblem(i18n.Text("remote.hostNotFound"))
		return false
	}
	if !host.TransferConfig().Enabled {
		w.reportProblem(i18n.Text("remote.enableTransferFirst"))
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
	action := dismissibleDropdown(c, ui.Dropdown(c, []ui.MenuItem{localizedRemoteFilesEntry()}).Trigger(ui.TriggerClick), func() {
		if shape {
			terminal := i18n.Text("sidebar.terminal")
			label := i18n.Text("sidebar.conversationViewMenu", "name", title, "view", terminal)
			shapeMenuTrigger(c, terminal, label, lucide.ChevronDown, w.tabs.active == tab.ID)
		} else {
			ui.IconButton(c, lucide.Ellipsis, i18n.Text("remote.tabActions", "name", title)).Size(20, 14)
		}
	}).Clicked()
	if action == remoteFilesEntry.Key {
		w.openSSHTabFiles(s, tab, "")
	}
	return action != ""
}
