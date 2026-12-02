package window

import (
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

var sshHostColors = []struct{ name, color string }{
	{"默认", ""},
	{"红色", "#dc2626"},
	{"橙色", "#ea7a1f"},
	{"黄色", "#ca8a04"},
	{"绿色", "#16a34a"},
	{"蓝色", "#2563eb"},
	{"紫色", "#7c3aed"},
}

func (w *Window) sshAppearanceSettings(c *ui.Context, host *model.SSHHost) {
	sshDraftCard(c,
		func() {
			sshDraftRow(c, "主机颜色", "显示在侧栏与该主机的标签上", func() {
				ui.Row(c, func() {
					for _, item := range sshHostColors {
						ui.Key(c, item.name, func() {
							color := c.Theme.TextTertiary
							if item.color != "" {
								color = theme.Hex(item.color)
							}
							box := ui.Div(c, layout.Size(16, 16), layout.Shrink(0)).Bg(color).Radius(8).
								Semantics(a11y.RoleButton, "主机颜色 · "+item.name)
							action := box.Focusable(input.CursorPointer)
							if item.color == host.Color {
								box.Border(2, c.Theme.Text).A11yState(a11y.Selected)
							}
							if action.FocusVisible {
								box.Border(2, c.Theme.FocusRing)
							}
							if action.Clicked {
								host.Color = item.color
								c.Invalidate()
							}
						})
					}
				}, layout.Gap(5), layout.Middle())
			})
		},
		func() {
			sshDraftRow(c, "标为生产环境", "终端显示红色边框与「生产」标记", func() {
				ui.Switch(c, &host.Production).A11yLabel("标为生产环境").Changed()
			})
		},
		func() {
			sshDraftRow(c, "单独终端配色", "覆盖此主机的默认终端配色", func() {
				options := []ui.Option{{Label: "继承窗口"}}
				found := host.TerminalScheme == ""
				for _, scheme := range w.terminalAppearance().schemes() {
					options = append(options, ui.Option{Label: scheme.Name, Value: scheme.ID})
					found = found || scheme.ID == host.TerminalScheme
				}
				if !found {
					options = append(options, ui.Option{Label: "方案不可用 · 继承窗口", Value: host.TerminalScheme})
				}
				dismissibleSelect(c, func() *ui.SelectW {
					return ui.Select(c, &host.TerminalScheme, options).A11yLabel("单独终端配色")
				})
			})
		},
	)
}

func (w *Window) openSSHAppearance(host string) {
	if profile := w.state.SSHHost(host); profile != nil {
		w.openSettingsSection("主机")
		w.beginSSHHost(*profile)
		w.sshForm.appearanceOnly = true
	}
}

func (w *Window) sessionSSHHost(session model.Session) string {
	if len(session.Tabs) != 0 {
		return session.Tabs[0].HostID
	}
	return ""
}

func sshHostColor(host *model.SSHHost) (theme.Color, bool) {
	if host == nil {
		return theme.Color{}, false
	}
	if color, ok := parseSchemeColor(host.Color); ok {
		return color, true
	}
	if host.Production {
		return theme.Hex("#dc2626"), true
	}
	return theme.Color{}, false
}

func (w *Window) sshHostDot(c *ui.Context, id string) {
	if color, ok := sshHostColor(w.state.SSHHost(id)); ok {
		ui.Div(c, layout.Size(7, 7), layout.Shrink(0)).Bg(color).Radius(4).A11yHidden()
	}
}

func (w *Window) sidebarSSHHostHeading(c *ui.Context, id string) {
	host := w.state.SSHHost(id)
	if host == nil {
		return
	}
	ui.Key(c, "sidebar-host:"+id, func() {
		row := ui.Row(c, func() {
			w.sshHostDot(c, id)
			ui.Text(c, host.Name).Size(11).Secondary().NoWrap().Ellipsis()
		}, layout.H(21), layout.PadVH(0, 8), layout.Gap(6), layout.Middle()).
			Semantics(a11y.RoleButton, "主机 "+host.Name)
		if row.Focusable(input.CursorPointer).Clicked {
			w.openSSHAppearance(id)
		}
		w.sidebarHostContext(c, row.ID(), id)
	})
}

func (w *Window) drawSidebarHostRows(c *ui.Context, group string, sessions []model.Session, draw func(model.Session, string)) {
	if group != model.Ungrouped {
		for _, session := range sessions {
			draw(session, group)
		}
		return
	}
	hostRows := make(map[string][]model.Session)
	var hostOrder []string
	for _, session := range sessions {
		host := w.sessionSSHHost(session)
		if host == "" {
			draw(session, group)
			continue
		}
		if _, found := hostRows[host]; !found {
			hostOrder = append(hostOrder, host)
		}
		hostRows[host] = append(hostRows[host], session)
	}
	for _, host := range hostOrder {
		w.sidebarSSHHostHeading(c, host)
		for _, session := range hostRows[host] {
			draw(session, group)
		}
	}
}

func (w *Window) sidebarHostContext(c *ui.Context, id ui.ID, host string) {
	if host == "" || w.client == nil {
		return
	}
	if point, ok := c.ContextMenuFor(id); ok {
		contextMenuAt(c, id, point, []ui.MenuItem{{Key: "appearance", Label: "主机外观…"}}, func(key string) {
			if key == "appearance" {
				w.openSSHAppearance(host)
			}
		})
	}
}
