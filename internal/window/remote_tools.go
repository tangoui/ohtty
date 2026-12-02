package window

import (
	"strconv"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) remoteToolsAvailable() bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.RemoteToolsV1 != 0
}

func (w *Window) isRemoteInspectionTab() bool {
	tab := w.currentTab(w.state.Session(w.view.session))
	return tab != nil && tab.HostID != ""
}

func (w *Window) openRemoteTab(kind model.TabKind, relative []byte) {
	w.openRemoteTabFrom(kind, relative, w.view.tab)
}

func (w *Window) openRemoteTabFrom(kind model.TabKind, relative []byte, tabID string) {
	if !w.remoteToolsAvailable() {
		return
	}
	if kind == model.SFTPTab {
		if session := w.state.Session(w.view.session); session != nil {
			if tab := session.Tab(tabID); tab != nil && tab.HostID != "" && !w.fileTransferEnabled(tab.HostID) {
				return
			}
		}
	}
	w.requestInspection("tabs:remote", ipc.Control{Op: "openRemoteTab", TabKind: kind, TabID: tabID, PaneID: w.view.pane, Inspect: ipc.InspectionRequest{Path: relative}}, func(reply inspectionReply) {
		if reply.err != nil {
			w.reportProblem(reply.err.Error())
			return
		}
		if reply.state != nil {
			w.update(*reply.state)
		}
		w.activateTabLocally(reply.tabID)
	})
}

type forwardView struct {
	open                 bool
	rule                 model.SSHForward
	bindPort, targetPort string
	rules                []model.SSHForward
}

func (w *Window) forwardPanel(c *ui.Context) {
	f := &w.forward
	if !f.open {
		return
	}
	ui.Column(c, func() {
		ui.Row(c, func() {
			ui.Text(c, "SSH 端口转发")
			if ui.Button(c, "关闭").Small().Text().Clicked() {
				f.open = false
			}
		}, layout.Gap(8), layout.Middle())
		for _, rule := range f.rules {
			ui.Row(c, func() {
				description := rule.Kind + " · " + rule.BindHost + ":" + strconv.Itoa(rule.BindPort)
				if rule.Kind != "D" {
					description += " → " + rule.TargetHost + ":" + strconv.Itoa(rule.TargetPort)
				}
				ui.Text(c, description)
				if rule.Saved {
					ui.Tag(c, "已保存").Color("outline")
				} else {
					ui.Text(c, "本次连接").Secondary()
				}
				if rule.Error != "" {
					ui.Text(c, rule.Error).Secondary()
				}
				if rule.Paused || rule.Error != "" {
					if ui.Button(c, "启用").Small().Clicked() {
						w.runForward("sshForwardStart", rule)
					}
				} else if ui.Button(c, "暂停").Small().Clicked() {
					w.runForward("sshForwardPause", rule)
				}
				if ui.Button(c, "移除").Small().Text().Clicked() {
					w.runForward("sshForwardStop", rule)
				}
			}, layout.Gap(8))
		}
		if pick := dismissibleDropdown(c, ui.Dropdown(c, []ui.MenuItem{{Key: "L", Label: "本地"}, {Key: "R", Label: "远程"}, {Key: "D", Label: "动态 SOCKS5"}}).Trigger(ui.TriggerClick), func() { ui.Button(c, f.rule.Kind).Small() }).Clicked(); pick != "" {
			f.rule.Kind = pick
		}
		ui.Row(c, func() {
			ui.Input(c, &f.rule.BindHost).Placeholder("127.0.0.1").A11yLabel("监听地址").Changed()
			ui.Input(c, &f.bindPort).Placeholder("监听端口").Changed()
			if f.rule.Kind != "D" {
				ui.Input(c, &f.rule.TargetHost).Placeholder("目标主机").Changed()
				ui.Input(c, &f.targetPort).Placeholder("目标端口").Changed()
			}
		}, layout.Gap(6))
		ui.Row(c, func() {
			ui.Switch(c, &f.rule.Saved).A11yLabel("保存到主机").Changed()
			ui.Text(c, "保存到主机")
			if ui.Button(c, "启动转发").Small().Clicked() {
				f.rule.BindPort, _ = strconv.Atoi(f.bindPort)
				f.rule.TargetPort, _ = strconv.Atoi(f.targetPort)
				f.rule.ID = ""
				w.runForward("sshForwardStart", f.rule)
			}
		}, layout.Gap(8), layout.Middle())
	}, layout.Pad(10), layout.Gap(5)).Bg(c.Theme.BgContainer)
}

func (w *Window) runForward(op string, rule model.SSHForward) {
	w.call(ipc.Control{Op: op, SessionID: w.view.session, TabID: w.view.tab, PaneID: w.view.pane, ForwardRule: rule}, func(reply ipc.Result) {
		w.forward.rules = reply.ForwardRules
	})
}

func (w *Window) showForwards() {
	if !w.forward.open {
		w.forward.rule.Kind = "L"
	}
	w.forward.open = !w.forward.open
	if w.forward.open {
		w.runForward("sshForwardList", model.SSHForward{})
	}
}
