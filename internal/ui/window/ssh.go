package window

import (
	"context"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) supportsSSH() bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.TerminalSSHV1 != 0
}

func (w *Window) sshMenuItems(prefix string) []ui.MenuItem {
	items := make([]ui.MenuItem, 0, len(w.state.SSHHosts)+1)
	for _, h := range w.state.SSHHosts {
		if prefix != "sftp:" && !h.HasSSH() {
			continue
		}
		items = append(items, ui.MenuItem{Key: prefix + h.ID, Label: h.Name, Icon: lucide.Server})
	}
	return append(items, ui.MenuItem{Key: "ssh-settings", Label: i18n.Text("remote.manageSSHHosts"), Icon: lucide.Settings})
}

func (w *Window) runSSHEntry(action string) bool {
	if action == "ssh-settings" {
		w.openSettingsSection(hostsSection)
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
			if host := w.state.SSHHost(id); host == nil || !host.HasSSH() {
				return true
			}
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

// openSSHHostTerminal opens a new SSH terminal tab for host in the current
// session, or in a new session when none is selected.
func (w *Window) openSSHHostTerminal(host string) {
	if h := w.state.SSHHost(host); h == nil || !h.HasSSH() {
		return
	}
	w.call(ipc.Control{Op: "createSSHTab", SessionID: w.view.session, Name: host}, func(result ipc.Result) {
		w.showSession(result.SessionID)
		w.activateTabLocally(result.TabID)
		w.setPane(result.PaneID)
	})
}

func (w *Window) openSFTPHost(host string) {
	if !w.remoteToolsAvailable() || !w.fileTransferEnabled(host) {
		return
	}
	if h := w.state.SSHHost(host); h.TransferConfig().Protocol != model.SFTP {
		w.openHostFileTab(w.view.session, "", "", host)
		return
	}
	if session := w.state.Session(w.view.session); session != nil {
		if current := w.currentTab(session); current != nil && current.Kind == model.SSHTab && current.HostID == host {
			w.openRemoteTab(model.SFTPTab, nil)
			return
		}
		for _, tab := range session.Tabs {
			if tab.Kind != model.SSHTab || tab.HostID != host {
				continue
			}
			for _, pane := range tab.Panes {
				if pane.Status == model.Running {
					w.openHostFileTab(session.ID, tab.ID, pane.ID, host)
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
		message := sshStatusMessage(state)
		if message == "" {
			message = i18n.Text("remote.preparingTerminal")
		}
		ui.Text(c, message).Secondary()
		switch state.Stage {
		case "trust":
			ui.Row(c, func() {
				if ui.Button(c, i18n.Text("remote.trustFingerprint")).Small().Clicked() {
					w.sshRequest(pane, ipc.Control{Op: "sshAnswer", Sequence: state.PromptID, SSHAnswers: []string{"yes"}}, nil)
				}
				if ui.Button(c, i18n.Text("remote.reject")).Small().Clicked() {
					w.sshRequest(pane, ipc.Control{Op: "sshAnswer", Sequence: state.PromptID, SSHAnswers: []string{"no"}}, nil)
				}
			}, layout.Gap(8))
		case "mfa", "auth":
			if state.PromptID == 0 {
				break
			}
			for i, prompt := range state.Questions {
				switch prompt {
				case "SSH 密码":
					prompt = i18n.Text("remote.sshPassword")
				case "私钥口令":
					prompt = i18n.Text("remote.privateKeyPassphrase")
				}
				ui.Input(c, &view.answers[i]).A11yLabel(prompt).Placeholder(prompt).Password().Changed()
			}
			if ui.Button(c, i18n.Text("remote.submitAuthentication")).Small().Clicked() {
				answers := append([]string(nil), view.answers...)
				clear(view.answers)
				w.sshRequest(pane, ipc.Control{Op: "sshAnswer", Sequence: state.PromptID, SSHAnswers: answers}, nil)
			}
		case "failed":
			if ui.Button(c, i18n.Text("sidebar.retryConnection")).Small().Clicked() {
				w.sshRequest(pane, ipc.Control{Op: "sshRetry"}, nil)
			}
			if sshLegacyAlgorithmProblem(state.Message) {
				if ui.Button(c, i18n.Text("remote.retryLegacyAlgorithms")).Small().Clicked() {
					w.sshRequest(pane, ipc.Control{Op: "sshRetry", Active: true}, nil)
				}
			}
			if ui.Button(c, i18n.Text("remote.hostSettings")).Small().Clicked() {
				w.openSettingsSection(hostsSection)
			}
		}
	}, layout.Pad(12), layout.Gap(6)).Bg(c.Theme.BgContainer)
}

func sshLegacyAlgorithmProblem(message string) bool {
	// Accept the status text sent by older hosts as well as the English form.
	return strings.Contains(message, "没有共同的 SSH 算法") ||
		strings.Contains(message, "No common SSH algorithm")
}

func sshStatusMessage(state model.SSHStatus) string {
	// Status frames from older hosts carry text alongside the stable stage.
	message := state.Message
	switch state.Stage {
	case "connecting":
		if name, ok := strings.CutPrefix(message, "正在连接 "); ok {
			return i18n.Text("remote.connectingNamedHost", "host", name)
		}
	case "auth":
		if name, ok := strings.CutPrefix(message, "正在认证 "); ok {
			return i18n.Text("remote.authenticatingNamedHost", "host", name)
		}
	case "reconnecting":
		switch message {
		case "正在等待 SSH 主机重新上线":
			return i18n.Text("remote.waitingForHost")
		case "原 SSH 通道已关闭，正在重新连接":
			return i18n.Text("remote.reconnectingChannel")
		case "等待原 SSH 通道恢复":
			return i18n.Text("remote.waitingForChannel")
		}
	case "shell":
		if message == "正在启动远程终端" {
			return i18n.Text("remote.startingRemoteTerminal")
		}
	case "failed":
		if message == i18n.T(i18n.Chinese, "remote.legacyAlgorithmError") {
			return i18n.Text("remote.legacyAlgorithmError")
		}
		if message == "远程主机未能启动终端" {
			return i18n.Text("remote.remoteTerminalFailed")
		}
	}
	return message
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
				w.reportProblem(err.Error())
			}
			if done != nil {
				done(result)
			}
		})
	}()
}
