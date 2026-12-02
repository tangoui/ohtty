package window

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/ohtty/internal/ssh/auth"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

type sshSettingsView struct {
	known                     []auth.KnownHostEntry
	knownLoaded, knownLoading bool
	knownError                string
	importOpen, importLoading bool
	imported                  []model.SSHHost
	importWarnings            []string
	importError               string
	stages                    map[string]string
	nextStatus                time.Time
	polling                   bool
}

func (w *Window) sshSettingsRequest(req ipc.Control, timeout time.Duration, done func(ipc.Result, error)) {
	if w.client == nil || w.ctx == nil {
		done(ipc.Result{}, fmt.Errorf("后台服务未连接"))
		return
	}
	active := w.client
	probe := req.Op == "testSSHHost" && w.manager != nil
	var profile ipc.Profile
	if probe {
		profile = w.manager.profile
	}
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, timeout)
		defer cancel()
		var reply ipc.Result
		var err error
		connection := active
		if probe {
			connection, err = client.Dial(ctx, profile)
			if err == nil {
				defer connection.Close()
			}
		}
		if err == nil {
			err = connection.Call(ctx, req, &reply)
		}
		w.post(func() {
			if w.client != active {
				done(ipc.Result{}, fmt.Errorf("后台服务连接已变化"))
				return
			}
			if err == nil && reply.State != nil {
				w.update(*reply.State)
			}
			done(reply, err)
		})
	}()
}

func sshSettingsCard(c *ui.Context, body func()) {
	ui.Column(c, body, layout.Gap(0), layout.MinW(0)).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(10).Clip()
}

func sshCardDivider(c *ui.Context) { ui.Div(c, layout.H(1)).Bg(c.Theme.BorderSecondary) }

func sshSettingsEmpty(c *ui.Context, message string, actions func()) {
	sshSettingsCard(c, func() {
		ui.Column(c, func() {
			ui.Text(c, message).Secondary()
			if actions != nil {
				ui.Row(c, actions, layout.Gap(8), layout.Middle())
			}
		}, layout.Center(), layout.PadVH(32, 16), layout.Gap(12), layout.MinH(112))
	})
}

func (w *Window) sshHostSettings(c *ui.Context) {
	w.pollSSHSettings(c)
	actions := func() {
		if ui.Button(c, "从 ~/.ssh/config 导入").Small().Disabled(!w.supportsSSH()).Clicked() {
			w.beginSSHImport()
		}
		label := "添加"
		if len(w.state.SSHHosts) == 0 {
			label = "添加主机"
		}
		if ui.Button(c, label).Icon(lucide.Plus).Small().Primary().Clicked() {
			w.beginSSHHost(model.SSHHost{})
		}
	}
	ui.Row(c, func() {
		ui.Text(c, "主机").Size(18).Weight(text.Medium).Layout(layout.Grow(1))
		if len(w.state.SSHHosts) != 0 {
			actions()
		}
	}, layout.Middle(), layout.Gap(8))
	if len(w.state.SSHHosts) == 0 {
		sshSettingsEmpty(c, "添加一台 SSH 主机，即可打开远程终端和文件。", actions)
		return
	}
	sshSettingsCard(c, func() {
		for i, host := range w.state.SSHHosts {
			if i > 0 {
				sshCardDivider(c)
			}
			ui.Key(c, host.ID, func() { w.sshHostRow(c, host) })
		}
	})
}

func sshHostOverview(sessions []model.Session, stages map[string]string, hostID string) (int, string) {
	count, status := 0, "未连接"
	for _, session := range sessions {
		matched := false
		for _, tab := range session.Tabs {
			if tab.Kind != model.SSHTab || tab.HostID != hostID {
				continue
			}
			for _, pane := range tab.Panes {
				if pane.Status != model.Running {
					continue
				}
				matched = true
				switch stages[pane.ID] {
				case "ready":
					status = "已连接"
				case "reconnecting":
					if status != "已连接" {
						status = "重连中"
					}
				}
			}
		}
		if matched {
			count++
		}
	}
	return count, status
}

func (w *Window) pollSSHSettings(c *ui.Context) {
	view := &w.sshSettings
	if !w.supportsSSH() || w.ctx == nil || view.polling {
		return
	}
	now := c.Now()
	if now.Before(view.nextStatus) {
		c.WakeAt(view.nextStatus)
		return
	}
	view.nextStatus = now.Add(2 * time.Second)
	c.WakeAt(view.nextStatus)
	type paneRef struct{ session, pane string }
	var panes []paneRef
	for _, session := range w.state.Sessions {
		for _, tab := range session.Tabs {
			if tab.Kind != model.SSHTab {
				continue
			}
			for _, pane := range tab.Panes {
				if pane.Status == model.Running {
					panes = append(panes, paneRef{session.ID, pane.ID})
				}
			}
		}
	}
	if len(panes) == 0 {
		view.stages = nil
		return
	}
	view.polling = true
	client := w.client
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 3*time.Second)
		defer cancel()
		stages := make(map[string]string, len(panes))
		for _, pane := range panes {
			if ctx.Err() != nil {
				break
			}
			var reply ipc.Result
			if client.Call(ctx, ipc.Control{Op: "sshStatus", SessionID: pane.session, PaneID: pane.pane}, &reply) == nil && reply.SSH != nil {
				stages[pane.pane] = reply.SSH.Stage
			}
		}
		w.post(func() {
			view.polling = false
			if w.client == client {
				view.stages = stages
			}
		})
	}()
}

func (w *Window) sshHostRow(c *ui.Context, host model.SSHHost) {
	count, status := sshHostOverview(w.state.Sessions, w.sshSettings.stages, host.ID)
	address := host.User + "@" + host.Host
	if host.Port != 22 {
		address = fmt.Sprintf("%s:%d", address, host.Port)
	}
	if jump := w.state.SSHHost(host.JumpID); jump != nil {
		address += " · 经 " + jump.Name
	}
	address += fmt.Sprintf(" · %d 个会话", count)
	if status == "重连中" {
		address += " · 重连中"
	}
	if !host.HasSSH() {
		f := host.TransferConfig()
		address = fmt.Sprintf("%s · %s@%s:%d", fileProtocolName(f.Protocol), f.User, f.Host, f.Port)
		status = "文件主机"
	}
	ui.Row(c, func() {
		color := c.Theme.TextTertiary
		if status == "已连接" {
			color = c.Theme.Success.Text
		} else if status == "重连中" {
			color = c.Theme.Warning.Text
		}
		ui.Tooltip(c, status, func() { ui.Div(c, layout.Size(8, 8)).Radius(4).Bg(color).Semantics(a11y.RoleText, status) })
		ui.Column(c, func() {
			ui.Text(c, host.Name).Weight(text.Medium).NoWrap().Ellipsis()
			ui.Text(c, address).Secondary().Size(c.Theme.FontSizeSM).NoWrap().Ellipsis()
		}, layout.Grow(1), layout.MinW(0), layout.Gap(3))
		if ui.Button(c, "终端").Text().Small().Icon(lucide.SquareTerminal).A11yLabel("在终端中打开 " + host.Name).Disabled(!host.HasSSH()).Clicked() {
			w.closeSettings()
			w.openSSHHostTerminal(host.ID)
		}
		if ui.Button(c, "文件").Text().Small().Icon(lucide.FolderOpen).A11yLabel("文件 " + host.Name).Disabled(!w.remoteToolsAvailable()).Clicked() {
			w.closeSettings()
			w.openSFTPHost(host.ID)
		}
		if ui.Button(c, "编辑").Text().Small().IconRight(lucide.ChevronRight).A11yLabel("编辑 " + host.Name).Clicked() {
			w.beginSSHHost(host)
		}
	}, layout.MinH(60), layout.Middle(), layout.PadVH(9, 16), layout.Gap(12))
}

func (w *Window) loadSSHKnown(op, id string) {
	view := &w.sshSettings
	if view.knownLoading {
		return
	}
	view.knownLoading, view.knownError = true, ""
	w.sshSettingsRequest(ipc.Control{Op: op, Name: id}, 5*time.Second, func(result ipc.Result, err error) {
		view.knownLoading, view.knownLoaded = false, true
		if err != nil {
			view.knownError = err.Error()
			return
		}
		view.known = result.SSHKnown
	})
}

func (w *Window) sshKnownSettings(c *ui.Context) {
	view := &w.sshSettings
	if w.supportsSSH() && !view.knownLoaded && !view.knownLoading && w.ctx != nil {
		w.loadSSHKnown("listSSHKnown", "")
	}
	ui.Row(c, func() {
		ui.Text(c, "已知主机").Size(18).Weight(text.Medium).Layout(layout.Grow(1))
		toolButton(c, lucide.RefreshCw, "刷新已知主机", view.knownLoading || !w.supportsSSH(), func() { w.loadSSHKnown("listSSHKnown", "") })
	}, layout.Middle())
	if view.knownError != "" {
		ui.Text(c, view.knownError).Color(c.Theme.Error.Text)
	}
	if len(view.known) == 0 {
		message := "首次连接并确认指纹后会出现在这里"
		if view.knownLoading {
			message = "正在读取已知主机…"
		}
		sshSettingsEmpty(c, message, nil)
		return
	}
	sshSettingsCard(c, func() {
		columns := func(host, kind, fingerprint, at string, action func()) {
			ui.Row(c, func() {
				ui.Text(c, host).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.W(0), layout.MinW(0))
				ui.Text(c, kind).Secondary().Size(12).NoWrap().Ellipsis().Layout(layout.W(118), layout.Shrink(0))
				ui.Text(c, fingerprint).Secondary().Size(12).NoWrap().Ellipsis().Layout(layout.W(142), layout.Shrink(0))
				ui.Text(c, at).Secondary().NoWrap().Ellipsis().Layout(layout.W(125), layout.Shrink(0))
				ui.Row(c, action, layout.W(34), layout.Shrink(0), layout.Middle())
			}, layout.MinH(42), layout.Middle(), layout.PadVH(6, 12), layout.Gap(6))
		}
		columns("主机:端口", "类型", "指纹", "首次信任时间", func() {})
		for _, entry := range view.known {
			sshCardDivider(c)
			host := strings.Join(entry.Hosts, ", ")
			if name, port, err := net.SplitHostPort(host); err == nil {
				host = net.JoinHostPort(name, port)
			}
			if len(entry.Hosts) == 1 && !strings.HasPrefix(host, "[") && !strings.HasPrefix(host, "|") && !strings.ContainsAny(host, "*:?") {
				host += ":22"
			}
			fingerprint := entry.Fingerprint
			if len(fingerprint) > 19 {
				fingerprint = fingerprint[:13] + "…" + fingerprint[len(fingerprint)-4:]
			}
			at := "—"
			if entry.TrustedAt != nil {
				at = entry.TrustedAt.Local().Format("2006-01-02 15:04")
			}
			columns(host, entry.Algorithm, fingerprint, at, func() {
				toolButton(c, lucide.Trash2, "删除信任记录 "+host, view.knownLoading || !w.supportsSSH(), func() { w.loadSSHKnown("removeSSHKnown", entry.ID) })
			})
		}
	})
}

func (w *Window) beginSSHImport() {
	view := &w.sshSettings
	view.importOpen, view.importLoading = true, true
	view.imported, view.importWarnings, view.importError = nil, nil, ""
	w.sshSettingsRequest(ipc.Control{Op: "importSSH"}, 5*time.Second, func(result ipc.Result, err error) {
		view.importLoading = false
		if err != nil {
			view.importError = err.Error()
			return
		}
		view.imported, view.importWarnings = result.SSHHosts, result.SSHWarnings
	})
}

func (w *Window) sshImportDrawer(c *ui.Context) {
	view := &w.sshSettings
	if !view.importOpen {
		return
	}
	adaptiveDrawer(c, &view.importOpen, "导入 SSH 配置").MaskClosable(!view.importLoading).Keyboard(!view.importLoading).Closable(!view.importLoading).Footer(func() {
		ui.Row(c, func() {
			ui.Div(c, layout.Grow(1))
			if ui.Button(c, "取消导入").Small().Disabled(view.importLoading).Clicked() {
				view.importOpen = false
			}
			if ui.Button(c, "导入主机").Small().Primary().Disabled(view.importLoading || len(view.imported) == 0).Clicked() {
				view.importLoading = true
				w.sshSettingsRequest(ipc.Control{Op: "saveSSHImport", SSHImport: view.imported}, 5*time.Second, func(_ ipc.Result, err error) {
					view.importLoading = false
					if err != nil {
						view.importError = err.Error()
						return
					}
					view.importOpen = false
				})
			}
		}, layout.Gap(8), layout.Middle())
	}).Body(func() {
		if view.importError != "" {
			ui.Text(c, view.importError).Color(c.Theme.Error.Text)
		}
		for _, warning := range view.importWarnings {
			ui.Text(c, warning).Secondary()
		}
		if len(view.imported) == 0 {
			message := "没有可导入的 SSH 主机。"
			if view.importLoading {
				message = "正在读取 SSH 配置…"
			}
			sshSettingsEmpty(c, message, nil)
			return
		}
		sshSettingsCard(c, func() {
			for i, host := range view.imported {
				if i != 0 {
					sshCardDivider(c)
				}
				sshDraftRow(c, host.Name, host.User+"@"+host.Host, func() {
					if ui.Button(c, "预览").Small().Text().A11yLabel("预览 " + host.Name).Clicked() {
						view.importOpen = false
						host.ID, host.JumpID = "", ""
						w.beginSSHHost(host)
					}
				})
			}
		})
	})
}
