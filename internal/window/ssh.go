package window

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/ohssh/internal/ssh/auth"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

type sshEditor struct {
	host         model.SSHHost
	port, secret string
	totp         string
	known        []auth.KnownHostEntry
	viewingKnown bool
	open         bool
	imported     []model.SSHHost
	warnings     []string
}

func (w *Window) supportsSSH() bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.TerminalSSHV1 != 0
}

func (w *Window) beginSSHHost(host model.SSHHost) {
	if host.Port == 0 {
		host.Port, host.Auth, host.IntegrateShell = 22, "agent", true
	}
	w.sshForm = sshEditor{host: host, port: strconv.Itoa(host.Port), open: true}
}

func (w *Window) sshMenuItems(prefix string) []ui.MenuItem {
	items := make([]ui.MenuItem, 0, len(w.state.SSHHosts)+1)
	for _, h := range w.state.SSHHosts {
		items = append(items, ui.MenuItem{Key: prefix + h.ID, Label: h.Name, Icon: lucide.Server})
	}
	return append(items, ui.MenuItem{Key: "ssh-settings", Label: "管理 SSH 主机…", Icon: lucide.Settings})
}

func (w *Window) runSSHEntry(action string) bool {
	if action == "ssh-settings" {
		w.openSettingsSection("主机")
		return true
	}
	if host, ok := strings.CutPrefix(action, "sftp:"); ok {
		w.openSFTPHost(host)
		return true
	}
	for _, entry := range []struct {
		prefix     string
		newSession bool
	}{{"ssh-tab:", false}, {"ssh-session:", true}} {
		if id, ok := strings.CutPrefix(action, entry.prefix); ok {
			session := w.view.session
			directory := ""
			if entry.newSession {
				session = ""
			} else if current := w.state.Session(session); current != nil {
				if tab := current.Tab(w.view.tab); tab != nil && tab.Kind == model.SSHTab && tab.HostID == id {
					if pane := current.Pane(w.view.pane); pane != nil {
						directory = pane.CurrentDir
					}
				}
			}
			w.call(ipc.Control{Op: "createSSHTab", SessionID: session, Name: id, Dir: directory}, func(result ipc.Result) {
				w.showSession(result.SessionID)
				w.activateTabLocally(result.TabID)
				w.setPane(result.PaneID)
			})
			return true
		}
	}
	return false
}

func (w *Window) openSFTPHost(host string) {
	if !w.remoteToolsAvailable() {
		return
	}
	if session := w.state.Session(w.view.session); session != nil {
		if current := w.currentTab(session); current != nil && current.HostID == host {
			w.openRemoteTab(model.SFTPTab, nil)
			return
		}
		for _, tab := range session.Tabs {
			if tab.Kind != model.SSHTab || tab.HostID != host {
				continue
			}
			for _, pane := range tab.Panes {
				if pane.Status == model.Running {
					w.showPane(pane.ID)
					w.sftpAfterConnect = pane.ID
					return
				}
			}
		}
	}
	w.call(ipc.Control{Op: "createSSHTab", SessionID: w.view.session, Name: host}, func(result ipc.Result) {
		w.showSession(result.SessionID)
		w.activateTabLocally(result.TabID)
		w.setPane(result.PaneID)
		w.sftpAfterConnect = result.PaneID
	})
}

func (w *Window) loadSSHKnown(request ipc.Control) {
	w.call(request, func(result ipc.Result) {
		w.sshForm.known = result.SSHKnown
		w.sshForm.viewingKnown = true
	})
}
func (w *Window) sshHostSettings(c *ui.Context) {
	if !w.supportsSSH() {
		return
	}
	state := &w.sshForm
	ui.Row(c, func() {
		if ui.Button(c, "已知主机").Small().Clicked() {
			w.loadSSHKnown(ipc.Control{Op: "listSSHKnown"})
		}
		if ui.Button(c, "添加主机").Small().Icon(lucide.Plus).Clicked() {
			w.beginSSHHost(model.SSHHost{})
		}
		if ui.Button(c, "导入 SSH 配置").Small().Clicked() {
			w.call(ipc.Control{Op: "importSSH"}, func(result ipc.Result) { state.imported, state.warnings = result.SSHHosts, result.SSHWarnings })
		}
	}, layout.Gap(8))
	if state.viewingKnown {
		settingsGroup(c, "已知主机", func() {
			if len(state.known) == 0 {
				ui.Text(c, "还没有已知主机")
			}
			for _, entry := range state.known {
				settingsRow(c, strings.Join(entry.Hosts, ", "), entry.Algorithm+" · "+entry.Fingerprint, func() {
					if ui.Button(c, "删除信任记录").Small().Danger().Clicked() {
						w.loadSSHKnown(ipc.Control{Op: "removeSSHKnown", Name: entry.ID})
					}
				})
			}
		})
	}

	for _, warning := range state.warnings {
		ui.Text(c, warning).Secondary()
	}
	if len(state.imported) > 0 {
		if ui.Button(c, "确认导入主机").Small().Primary().Clicked() {
			w.call(ipc.Control{Op: "saveSSHImport", SSHImport: append([]model.SSHHost(nil), state.imported...)}, func(ipc.Result) {
				state.imported, state.warnings = nil, nil
			})
		}
	}
	for _, host := range state.imported {
		if ui.Button(c, "预览 "+host.Name).Small().Clicked() {
			host.ID, host.JumpID = "", ""
			w.beginSSHHost(host)
		}
	}
	if state.open {
		w.sshHostForm(c)
	}
	for _, host := range w.state.SSHHosts {
		settingsRow(c, host.Name, host.User+" · "+host.Host, func() {
			ui.Row(c, func() {
				if ui.Button(c, "连接").Small().Clicked() {
					w.closeSettings()
					w.runSSHEntry("ssh-tab:" + host.ID)
				}
				if ui.Button(c, "编辑").Small().Clicked() {
					w.beginSSHHost(host)
				}
				if ui.Button(c, "删除").Small().Danger().Clicked() {
					w.call(ipc.Control{Op: "deleteSSHHost", Name: host.ID}, nil)
				}
			}, layout.Gap(5))
		})
	}
}

func (w *Window) sshHostForm(c *ui.Context) {
	f := &w.sshForm
	h := &f.host
	field := func(title string, value *string, secret bool) func() {
		return func() {
			settingsRow(c, title, "", func() {
				input := ui.Input(c, value).A11yLabel(title).Layout(layout.W(200), layout.MinW(80))
				if secret {
					input.Password()
				}
				input.Changed()
			})
		}
	}
	authLabels := map[string]string{"agent": "SSH Agent", "password": "密码", "key": "私钥", "interactive": "键盘交互 / MFA"}
	authRow := func() {
		settingsRow(c, "认证方式", "", func() {
			menu := []ui.MenuItem{{Key: "agent", Label: authLabels["agent"]}, {Key: "password", Label: authLabels["password"]}, {Key: "key", Label: authLabels["key"]}, {Key: "interactive", Label: authLabels["interactive"]}}
			if choice := ui.Dropdown(c, menu).Trigger(ui.TriggerClick).Body(func() { ui.Button(c, authLabels[h.Auth]).Small() }).Clicked(); choice != "" {
				h.Auth = choice
			}
		})
	}
	jump := func() {
		settingsRow(c, "跳板机", "", func() {
			items := []ui.MenuItem{{Key: "none", Label: "直连"}}
			title := "直连"
			for _, host := range w.state.SSHHosts {
				if host.ID != h.ID {
					items = append(items, ui.MenuItem{Key: host.ID, Label: host.Name})
				}
				if host.ID == h.JumpID {
					title = host.Name
				}
			}
			if choice := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Body(func() { ui.Button(c, title).Small() }).Clicked(); choice != "" {
				if choice == "none" {
					choice = ""
				}
				h.JumpID = choice
			}
		})
	}
	settingsGroup(c, "SSH 主机", field("名称", &h.Name, false), field("地址", &h.Host, false), field("端口", &f.port, false), field("用户名", &h.User, false), authRow, field("私钥路径", &h.IdentityFile, false), field("保存密码或私钥口令到钥匙串", &f.secret, true), field("保存 TOTP 种子到钥匙串", &f.totp, true), jump, field("SOCKS5 地址（主机:端口）", &h.SOCKS, false),
		func() {
			settingsRow(c, "旧服务器算法兼容", "", func() { ui.Switch(c, &h.Legacy).A11yLabel("旧服务器算法兼容").Changed() })
		},
		func() {
			settingsRow(c, "远程 Shell 集成", "用临时启动参数启用目录跟随和命令提醒。", func() { ui.Switch(c, &h.IntegrateShell).A11yLabel("远程 Shell 集成").Changed() })
		},
	)
	ui.Row(c, func() {
		if ui.Button(c, "保存主机").Small().Primary().Clicked() {
			h.Port, _ = strconv.Atoi(strings.TrimSpace(f.port))
			secret, totp := f.secret, f.totp
			f.secret, f.totp = "", ""
			w.call(ipc.Control{Op: "saveSSHHost", SSHHost: *h, SSHSecret: secret, SSHTOTP: totp}, func(ipc.Result) { *f = sshEditor{} })
		}
		if ui.Button(c, "取消").Small().Clicked() {
			*f = sshEditor{}
		}
	}, layout.Gap(8))
}

type sshPaneView struct {
	next    time.Time
	pending bool
	state   model.SSHStatus
	answers []string
}

func (w *Window) paintSSHStatus(c *ui.Context, pane string) {
	if w.client == nil || w.ctx == nil {
		return
	}
	if w.sshPanes == nil {
		w.sshPanes = make(map[string]*sshPaneView)
	}
	view := w.sshPanes[pane]
	if view == nil {
		view = &sshPaneView{}
		w.sshPanes[pane] = view
	}
	now := c.Now()
	if !view.pending && !now.Before(view.next) {
		view.next = now.Add(425 * time.Millisecond)
		view.pending = true
		w.sshRequest(pane, ipc.Control{Op: "sshStatus"}, func(result ipc.Result) {
			view.pending = false
			if result.SSH == nil {
				return
			}
			if view.state.PromptID != result.SSH.PromptID {
				view.answers = make([]string, len(result.SSH.Questions))
			}
			view.state = *result.SSH
		})
	}
	if view.pending {
		c.WakeAt(now.Add(425 * time.Millisecond))
	} else {
		c.WakeAt(view.next)
	}
	state := view.state
	if state.Stage == "ready" {
		if w.sftpAfterConnect == pane && w.view.pane == pane {
			w.sftpAfterConnect = ""
			w.openRemoteTab(model.SFTPTab, nil)
		}
		return
	}
	ui.Column(c, func() {
		message := state.Message
		if message == "" {
			message = "正在准备远程终端…"
		}
		ui.Text(c, message).Secondary()
		switch state.Stage {
		case "trust":
			ui.Row(c, func() {
				if ui.Button(c, "信任指纹").Small().Clicked() {
					w.sshRequest(pane, ipc.Control{Op: "sshAnswer", Sequence: state.PromptID, SSHAnswers: []string{"yes"}}, nil)
				}
				if ui.Button(c, "拒绝").Small().Clicked() {
					w.sshRequest(pane, ipc.Control{Op: "sshAnswer", Sequence: state.PromptID, SSHAnswers: []string{"no"}}, nil)
				}
			}, layout.Gap(8))
		case "mfa", "auth":
			if state.PromptID == 0 {
				break
			}
			for i, prompt := range state.Questions {
				ui.Input(c, &view.answers[i]).A11yLabel(prompt).Placeholder(prompt).Password().Changed()
			}
			if ui.Button(c, "提交认证").Small().Clicked() {
				answers := append([]string(nil), view.answers...)
				clear(view.answers)
				w.sshRequest(pane, ipc.Control{Op: "sshAnswer", Sequence: state.PromptID, SSHAnswers: answers}, nil)
			}
		case "failed":
			if ui.Button(c, "重试连接").Small().Clicked() {
				w.sshRequest(pane, ipc.Control{Op: "sshRetry"}, nil)
			}
			if strings.Contains(state.Message, "没有共同的 SSH 算法") {
				if ui.Button(c, "启用旧算法重试").Small().Clicked() {
					w.sshRequest(pane, ipc.Control{Op: "sshRetry", Active: true}, nil)
				}
			}
			if ui.Button(c, "主机设置").Small().Clicked() {
				w.openSettingsSection("主机")
			}
		}
	}, layout.Pad(12), layout.Gap(6)).Bg(c.Theme.BgContainer)
}

func (w *Window) sshRequest(pane string, request ipc.Control, done func(ipc.Result)) {
	remote, session := w.client, w.view.session
	if remote == nil {
		return
	}
	request.SessionID, request.PaneID = session, pane
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 3*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, request, &result)
		w.post(func() {
			if err != nil && request.Op != "sshStatus" {
				w.problem = err.Error()
			}
			if done != nil {
				done(result)
			}
		})
	}()
}
