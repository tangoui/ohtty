package window

import (
	"context"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/platform/permissions"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

const (
	permissionsSection        = "权限"
	macOSPermissionsAvailable = permissions.Available
)

func applicationSettingsSections() []settingsSection {
	if macOSPermissionsAvailable {
		return append(slices.Clone(settingsSections), settingsSection{permissionsSection, lucide.Shield})
	}
	return settingsSections
}

type permissionsView struct {
	status                           *permissions.Snapshot
	expanded                         map[string]bool
	checking, requesting, restarting bool
	message                          string
}

func (w *Window) refreshPermissionStatus() {
	if !macOSPermissionsAvailable || w.manager == nil || w.client == nil || w.permissions.checking ||
		w.permissions.requesting || w.manager.restartingForPermissions {
		return
	}
	visible := w.settingsOpen && w.settingsSection == permissionsSection
	if !visible && w.manager.sidebar.PermissionHintDismissed {
		return
	}
	w.permissions.checking = true
	remote := w.client
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 4*time.Second)
		defer cancel()
		var response ipc.Result
		err := remote.Call(ctx, ipc.Control{Op: "macOSPermissions"}, &response)
		w.post(func() {
			w.permissions.checking = false
			if remote != w.client {
				w.refreshPermissionStatus()
				return
			}
			if err != nil || response.Permissions == nil {
				w.permissions.status = nil
				w.permissions.message = "暂时无法从后台服务读取权限。"
				return
			}
			w.permissions.status = response.Permissions
			w.permissions.message = ""
		})
	}()
}

func (w *Window) requestMacOSNotifications() {
	if w.permissions.requesting {
		return
	}
	w.permissions.requesting = true
	w.permissions.message = ""
	profile := w.manager.profile
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 2*time.Minute)
		defer cancel()
		remote, err := client.Dial(ctx, profile)
		var response ipc.Result
		if err == nil {
			defer remote.Close()
			err = remote.Call(ctx, ipc.Control{Op: "requestMacOSNotifications"}, &response)
		}
		w.post(func() {
			w.permissions.requesting = false
			if err != nil || response.Permissions == nil {
				w.permissions.message = "无法请求通知权限，请打开系统设置。"
				return
			}
			w.permissions.status = response.Permissions
		})
	}()
}

func (w *Window) restartPermissionsBackend() {
	m := w.manager
	if w.client == nil || m.launchForRestart == nil || m.restartingForPermissions {
		return
	}
	m.restartingForPermissions = true
	w.permissions.restarting = true
	w.permissions.message = ""
	remote := w.client
	go func() {
		// Finish restarting even if the initiating window closes.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := client.RestartDaemon(ctx, m.profile, remote, m.launchForRestart)
		m.app.Post(func() {
			m.restartingForPermissions = false
			for _, win := range m.windows {
				win.permissions.restarting = false
				win.permissions.status = nil
				if err != nil && w == win {
					win.permissions.message = "后台服务重启失败，请重试。"
				} else {
					win.refreshPermissionStatus()
				}
				win.invalidate()
			}
		})
	}()
}

func (w *Window) openPermissionPanel(panel permissions.Panel) {
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
		defer cancel()
		if err := permissions.OpenSettings(ctx, panel); err != nil {
			w.post(func() { w.permissions.message = "无法打开系统设置，请手动打开对应面板。" })
		}
	}()
}

func (w *Window) permissionHint(c *ui.Context) {
	if !macOSPermissionsAvailable || w.manager == nil || w.manager.sidebar.PermissionHintDismissed ||
		!permissionNeedsAttention(w.permissions.status) {
		return
	}
	ui.Row(c, func() {
		if ui.Button(c, "检查 macOS 权限").Text().Small().Icon(lucide.Shield).Clicked() {
			w.openSettingsSection(permissionsSection)
		}
		ui.Row(c, func() {}, layout.Grow(1))
		if ui.IconButton(c, lucide.X, "关闭权限提示").Size(24, 14).Clicked() {
			w.manager.sidebar.PermissionHintDismissed = true
			w.manager.scheduleSidebarWrite()
			for _, win := range w.manager.windows {
				win.invalidate()
			}
		}
	}, layout.Middle()).Bg(c.Theme.Warning.Bg).Radius(7)
}

func permissionNeedsAttention(s *permissions.Snapshot) bool {
	return s != nil && (s.Notification == permissions.Undetermined || s.Notification == permissions.Denied || s.FullDisk == permissions.Denied)
}

type permissionRow struct {
	name, use, steps string
	icon             *icon.Icon
	status           permissions.Status
	panel            permissions.Panel
}

func permissionRows(s permissions.Snapshot, localNetwork bool) []permissionRow {
	helper := "ohtty.app/Contents/Helpers/ohtty.app"
	if s.HelperPath != "" {
		helper = s.HelperPath
	}
	rows := []permissionRow{
		{name: "通知", use: "Agent 等待你的操作或命令完成时发出提醒。", icon: lucide.Bell, status: s.Notification, panel: permissions.Notifications,
			steps: "打开「系统设置 › 通知」，选择后台服务的 ohtty 条目，打开「允许通知」。首次授权也可以点「请求」。"},
		{name: "完全磁盘访问", use: "让终端和 Agent 访问受保护的文件。状态通过探测判断。", icon: lucide.HardDrive, status: s.FullDisk, panel: permissions.FullDisk,
			steps: "在「完全磁盘访问」点 ＋，按 ⌘⇧G，输入以下路径，然后添加并启用后台服务。\n" + helper + "\n授权后重启后台服务。运行中的终端和 Agent 会保留。要让它们使用新权限，可能需要重新打开对应的会话。"},
	}
	if localNetwork {
		rows = append(rows, permissionRow{name: "本地网络", use: "首次连接局域网主机时系统会询问。", icon: lucide.Network, panel: permissions.LocalNetwork,
			steps: "使用 SSH 或 SFTP 连接局域网主机，在系统提示中点「允许」。之后可在「隐私与安全性 › 本地网络」调整 ohtty 的权限。"})
	}
	for _, target := range s.Automation {
		rows = append(rows, permissionRow{name: "自动化 · " + target.Name, use: "点击外部终端通知时，跳到对应的终端标签。", icon: lucide.Terminal, status: target.Status, panel: permissions.Automation,
			steps: "点击该终端发来的 ohtty 通知，在 macOS 的控制请求中点「允许」。已有授权可在「自动化」中展开 ohtty 并调整 " + target.Name + " 的开关。目标 App 关闭时，系统可能无法返回状态。"})
	}
	return append(rows,
		permissionRow{name: "登录项和后台运行", use: "显示后台服务的登录项注册状态。", icon: lucide.Power, status: s.LoginItem, panel: permissions.LoginItems,
			steps: "在「通用 › 登录时启动」管理登录项。在 macOS「登录项与扩展」中可检查 ohtty 的后台运行开关。"},
		permissionRow{name: "钥匙串", use: "保存 SSH 和文件传输主机的密码。", icon: lucide.KeyRound,
			steps: "首次读取时，macOS 可能会请你确认。确认提示来自 ohtty 后，选择「始终允许」可避免反复确认。"},
	)
}

func permissionStatusLabel(row permissionRow) (string, string) {
	if row.panel == permissions.LoginItems {
		switch row.status {
		case permissions.Allowed:
			return "已注册", "success"
		case permissions.Denied:
			return "未注册", "warning"
		}
	}
	switch row.status {
	case permissions.Allowed:
		return "已允许", "success"
	case permissions.Denied:
		if row.panel == permissions.FullDisk {
			return "未允许", "warning"
		}
		return "已拒绝", "error"
	case permissions.Undetermined:
		return "未决定", "neutral"
	case permissions.Limited:
		return "有限允许", "warning"
	default:
		return "未知", "neutral"
	}
}

func (w *Window) permissionSettings(c *ui.Context) {
	view := &w.permissions
	ui.Row(c, func() {
		ui.Column(c, func() {
			ui.Text(c, "macOS 权限").Size(22).Weight(text.Semibold)
			ui.Text(c, "按需要开启 ohtty 后台服务使用的系统权限。").Secondary()
		}, layout.Grow(1), layout.MinW(0), layout.Gap(4))
		label := "重新检查"
		if view.checking {
			label = "检查中…"
		}
		if ui.Button(c, label).Small().Disabled(w.client == nil || view.checking || view.requesting || view.restarting).Clicked() {
			w.refreshPermissionStatus()
		}
	}, layout.Middle(), layout.Gap(12))
	if view.message != "" {
		ui.Text(c, view.message).Color(c.Theme.Warning.Text)
	}
	var status permissions.Snapshot
	if view.status != nil {
		status = *view.status
	}
	rows := permissionRows(status, permissions.HasLocalNetworkPanel())
	render := make([]func(), 0, len(rows))
	for _, row := range rows {
		render = append(render, func() {
			ui.Key(c, row.name, func() { w.drawPermissionRow(c, row) })
		})
	}
	settingsGroup(c, "", render...)
}

func (w *Window) drawPermissionRow(c *ui.Context, row permissionRow) {
	const (
		iconSize    = 16
		headerGap   = 10
		actionWidth = 112
	)
	view := &w.permissions
	ui.Column(c, func() {
		ui.Row(c, func() {
			ui.Icon(c, row.icon).Size(iconSize).Color(c.Theme.TextSecondary)
			ui.Column(c, func() {
				ui.Row(c, func() {
					ui.Text(c, row.name).Weight(text.Medium)
					if row.panel != "" {
						label, tone := permissionStatusLabel(row)
						permissionBadge(c, label, tone)
					}
				}, layout.Middle(), layout.Gap(8))
				ui.Text(c, row.use).Size(c.Theme.FontSizeSM).Secondary()
			}, layout.Grow(1), layout.MinW(0), layout.Gap(3))
			ui.Row(c, func() { w.permissionHeaderAction(c, row) },
				layout.W(actionWidth), layout.Shrink(0), layout.Middle(), layout.End())
			glyph := lucide.ChevronDown
			if view.expanded[row.name] {
				glyph = lucide.ChevronUp
			}
			if ui.IconButton(c, glyph, row.name+" · 详细步骤").Size(28, 15).Clicked() {
				if view.expanded == nil {
					view.expanded = make(map[string]bool)
				}
				view.expanded[row.name] = !view.expanded[row.name]
			}
		}, layout.Middle(), layout.Gap(headerGap))
		if view.expanded[row.name] {
			ui.Column(c, func() {
				ui.Text(c, row.steps).Size(c.Theme.FontSizeSM).Secondary()
				switch row.panel {
				case permissions.FullDisk:
					label := "重启后台服务"
					if view.restarting {
						label = "正在重启后台服务…"
					}
					if ui.Button(c, label).Small().Disabled(w.client == nil || w.manager.launch == nil ||
						w.manager.restartingForPermissions || view.requesting).Clicked() {
						w.restartPermissionsBackend()
					}
				case permissions.LoginItems:
					w.permissionPanelButton(c, row)
				case permissions.Notifications:
					if row.status == permissions.Undetermined {
						w.permissionPanelButton(c, row)
					}
				}
			}, layout.Margin(geom.Insets{Left: iconSize + headerGap}), layout.Gap(8))
		}
		// Stretch horizontally and keep the row's content height.
	}, layout.Stretch(), layout.Shrink(0), layout.PadVH(11, 14), layout.Gap(10))
}

func (w *Window) permissionHeaderAction(c *ui.Context, row permissionRow) {
	view := &w.permissions
	switch row.panel {
	case permissions.LoginItems:
		if ui.Button(c, "前往通用").Small().Clicked() {
			w.openSettingsSection("通用")
		}
	case permissions.Notifications:
		if row.status == permissions.Undetermined {
			if ui.Button(c, "请求").Small().Disabled(view.requesting || view.checking || w.client == nil).
				A11yLabel("请求通知权限").Clicked() {
				w.requestMacOSNotifications()
			}
			return
		}
		fallthrough
	case permissions.FullDisk, permissions.Automation, permissions.LocalNetwork:
		w.permissionPanelButton(c, row)
	}
}

func (w *Window) permissionPanelButton(c *ui.Context, row permissionRow) {
	if ui.Button(c, "打开系统设置").Small().A11yLabel(row.name + " · 打开系统设置").Clicked() {
		w.openPermissionPanel(row.panel)
	}
}

func permissionBadge(c *ui.Context, label, tone string) {
	fg, bg := c.Theme.TextSecondary, c.Theme.FillSecondary
	switch tone {
	case "success":
		fg, bg = c.Theme.Success.Text, c.Theme.Success.Bg
	case "warning":
		fg, bg = c.Theme.Warning.Text, c.Theme.Warning.Bg
	case "error":
		fg, bg = c.Theme.Error.Text, c.Theme.Error.Bg
	}
	ui.Row(c, func() {
		ui.Text(c, label).Size(c.Theme.FontSizeSM).Color(fg).NoWrap()
	}, layout.H(23), layout.Middle(), layout.PadVH(0, 8)).Bg(bg).Radius(6)
}
