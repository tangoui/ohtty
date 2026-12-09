package window

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	permissionui "github.com/tangoui/ohtty/internal/ui/platform/permissions"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

const (
	permissionsSection        = "permissions"
	macOSPermissionsAvailable = permissionui.Available
)

func systemSettingsSections() []settingsSection {
	sections := []settingsSection{{aboutSection, lucide.Info}}
	if macOSPermissionsAvailable {
		sections = append([]settingsSection{{permissionsSection, lucide.ShieldCheck}}, sections...)
	}
	return sections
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
	if !visible && w.manager.sidebar.PermissionHintDismissed && w.manager.sidebar.NotificationHintDismissed {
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
				w.permissions.message = "permissions.readFailed"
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
		remote, err := client.DialWindow(ctx, profile)
		var response ipc.Result
		if err == nil {
			defer remote.Close()
			err = remote.Call(ctx, ipc.Control{Op: "requestMacOSNotifications"}, &response)
		}
		w.post(func() {
			w.permissions.requesting = false
			if err != nil || response.Permissions == nil {
				w.permissions.message = "permissions.requestFailed"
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
					win.permissions.message = "permissions.restartFailed"
				} else {
					win.refreshPermissionStatus()
				}
				win.invalidate()
			}
		})
	}()
}

func (w *Window) openPermissionPanel(panel permissionui.Panel) {
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
		defer cancel()
		if err := permissionui.OpenSettings(ctx, panel); err != nil {
			w.post(func() { w.permissions.message = "permissions.openFailed" })
		}
	}()
}

func (w *Window) permissionHint(c *ui.Context) {
	if !macOSPermissionsAvailable || w.manager == nil || w.manager.sidebar.PermissionHintDismissed ||
		!permissionNeedsAttention(w.permissions.status) {
		return
	}
	ui.Row(c, func() {
		if ui.Button(c, i18n.Text("permissions.checkMacOS")).Text().Small().Icon(lucide.Shield).Clicked() {
			w.openSettingsSection(permissionsSection)
		}
		ui.Row(c, func() {}, layout.Grow(1))
		if ui.IconButton(c, lucide.X, i18n.Text("permissions.dismissHint")).Size(24, 14).Clicked() {
			w.manager.sidebar.PermissionHintDismissed = true
			w.manager.scheduleSidebarWrite()
			for _, win := range w.manager.windows {
				win.invalidate()
			}
		}
	}, layout.Middle()).Bg(c.Theme.Warning.Bg).Radius(7)
}

func permissionNeedsAttention(s *permissions.Snapshot) bool {
	return s != nil && (s.Notification == permissions.Undetermined || s.FullDisk == permissions.Denied)
}

type permissionRow struct {
	id               string
	name, use, steps string
	icon             *icon.Icon
	status           permissions.Status
	panel            permissionui.Panel
}

func permissionRows(s permissions.Snapshot, localNetwork bool) []permissionRow {
	helper := "ohtty.app/Contents/Helpers/ohtty.app"
	if s.HelperPath != "" {
		helper = s.HelperPath
	}
	rows := []permissionRow{
		{id: string(permissionui.Notifications), name: i18n.Text("permissions.notifications"), use: i18n.Text("permissions.notificationsUse"), icon: lucide.Bell, status: s.Notification, panel: permissionui.Notifications,
			steps: i18n.Text("permissions.notificationsSteps")},
		{id: string(permissionui.FullDisk), name: i18n.Text("permissions.fullDisk"), use: i18n.Text("permissions.fullDiskUse"), icon: lucide.HardDrive, status: s.FullDisk, panel: permissionui.FullDisk,
			steps: i18n.Text("permissions.fullDiskSteps", "path", helper)},
	}
	if localNetwork {
		rows = append(rows, permissionRow{id: string(permissionui.LocalNetwork), name: i18n.Text("permissions.localNetwork"), use: i18n.Text("permissions.localNetworkUse"), icon: lucide.Network, panel: permissionui.LocalNetwork,
			steps: i18n.Text("permissions.localNetworkSteps")})
	}
	for _, target := range s.Automation {
		rows = append(rows, permissionRow{id: string(permissionui.Automation) + ":" + target.Name, name: i18n.Text("permissions.automationName", "app", target.Name), use: i18n.Text("permissions.automationUse"), icon: lucide.Terminal, status: target.Status, panel: permissionui.Automation,
			steps: i18n.Text("permissions.automationSteps", "app", target.Name)})
	}
	return append(rows,
		permissionRow{id: string(permissionui.LoginItems), name: i18n.Text("permissions.loginItems"), use: i18n.Text("permissions.loginItemsUse"), icon: lucide.Power, status: s.LoginItem, panel: permissionui.LoginItems,
			steps: i18n.Text("permissions.loginItemsSteps")},
		permissionRow{id: "keychain", name: i18n.Text("permissions.keychain"), use: i18n.Text("permissions.keychainUse"), icon: lucide.KeyRound,
			steps: i18n.Text("permissions.keychainSteps")},
	)
}

func permissionStatusLabel(row permissionRow) (string, string) {
	if row.panel == permissionui.LoginItems {
		switch row.status {
		case permissions.Allowed:
			return i18n.Text("permissions.registered"), "success"
		case permissions.Denied:
			return i18n.Text("permissions.notRegistered"), "warning"
		}
	}
	switch row.status {
	case permissions.Allowed:
		return i18n.Text("permissions.allowed"), "success"
	case permissions.Denied:
		if row.panel == permissionui.FullDisk {
			return i18n.Text("permissions.notAllowed"), "warning"
		}
		return i18n.Text("permissions.denied"), "error"
	case permissions.Undetermined:
		return i18n.Text("permissions.undetermined"), "neutral"
	case permissions.Limited:
		return i18n.Text("permissions.limited"), "warning"
	default:
		return i18n.Text("permissions.unknown"), "neutral"
	}
}

func (w *Window) permissionSettings(c *ui.Context) {
	view := &w.permissions
	ui.Row(c, func() {
		ui.Column(c, func() {
			ui.Text(c, i18n.Text("permissions.title")).Size(22).Weight(text.Semibold)
			ui.Text(c, i18n.Text("permissions.description")).Secondary()
		}, layout.Grow(1), layout.MinW(0), layout.Gap(4))
		label := i18n.Text("permissions.recheck")
		if view.checking {
			label = i18n.Text("permissions.checking")
		}
		if ui.Button(c, label).Small().Disabled(w.client == nil || view.checking || view.requesting || view.restarting).Clicked() {
			w.refreshPermissionStatus()
		}
	}, layout.Middle(), layout.Gap(12))
	if view.message != "" {
		ui.Text(c, i18n.Text(view.message)).Color(c.Theme.Warning.Text)
	}
	var status permissions.Snapshot
	if view.status != nil {
		status = *view.status
	}
	rows := permissionRows(status, permissionui.HasLocalNetworkPanel())
	render := make([]func(), 0, len(rows))
	for _, row := range rows {
		render = append(render, func() {
			ui.Key(c, row.id, func() { w.drawPermissionRow(c, row) })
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
			if view.expanded[row.id] {
				glyph = lucide.ChevronUp
			}
			if ui.IconButton(c, glyph, i18n.Text("permissions.details", "permission", row.name)).Size(28, 15).Clicked() {
				if view.expanded == nil {
					view.expanded = make(map[string]bool)
				}
				view.expanded[row.id] = !view.expanded[row.id]
			}
		}, layout.Middle(), layout.Gap(headerGap))
		if view.expanded[row.id] {
			ui.Column(c, func() {
				ui.Text(c, row.steps).Size(c.Theme.FontSizeSM).Secondary()
				switch row.panel {
				case permissionui.FullDisk:
					label := i18n.Text("permissions.restart")
					if view.restarting {
						label = i18n.Text("permissions.restarting")
					}
					if ui.Button(c, label).Small().Disabled(w.client == nil || w.manager.launch == nil ||
						w.manager.restartingForPermissions || view.requesting).Clicked() {
						w.restartPermissionsBackend()
					}
				case permissionui.LoginItems:
					w.permissionPanelButton(c, row)
				case permissionui.Notifications:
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
	case permissionui.LoginItems:
		if ui.Button(c, i18n.Text("permissions.openGeneral")).Small().Clicked() {
			w.openSettingsSection(generalSection)
		}
	case permissionui.Notifications:
		if row.status == permissions.Undetermined {
			if ui.Button(c, i18n.Text("permissions.request")).Small().Disabled(view.requesting || view.checking || w.client == nil).
				A11yLabel(i18n.Text("permissions.requestNotifications")).Clicked() {
				w.requestMacOSNotifications()
			}
			return
		}
		fallthrough
	case permissionui.FullDisk, permissionui.Automation, permissionui.LocalNetwork:
		w.permissionPanelButton(c, row)
	}
}

func (w *Window) permissionPanelButton(c *ui.Context, row permissionRow) {
	if ui.Button(c, i18n.Text("permissions.openSettings")).Small().A11yLabel(i18n.Text("permissions.openSettingsFor", "permission", row.name)).Clicked() {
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
