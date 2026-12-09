package window

import (
	"crypto/rand"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type sshHostDraft struct {
	host               model.SSHHost
	port, secret, totp string
	fileConfig         model.FileTransferConfig
	ftpPort, ftpSecret string
}

type sshEditor struct {
	sshHostDraft
	initial            sshHostDraft
	dismiss            draftDismiss
	fileChanged        bool
	page, message      string
	open, busy, failed bool
	appearanceOnly     bool
	confirmDelete      bool
	forward            *sshForwardDraft
	probe              *sshProbeStatus
}

type sshProbeStatus struct {
	draft           sshHostDraft
	elapsed         time.Duration
	detail          string
	expanded, stale bool
}

type sshForwardFields struct {
	rule                 model.SSHForward
	bindPort, targetPort string
}

type sshForwardDraft struct {
	sshForwardFields
	initial sshForwardFields
}

func (w *Window) beginSSHHost(host model.SSHHost) {
	if host.Port == 0 {
		host.Port, host.Auth, host.IntegrateShell = 22, "agent", true
	}
	host.ForwardRules = slices.Clone(host.ForwardRules)
	f := host.TransferConfig()
	ftpPort := f.Port
	if ftpPort == 0 {
		ftpPort = 21
	}
	draft := sshHostDraft{host: host, port: strconv.Itoa(host.Port), fileConfig: f, ftpPort: strconv.Itoa(ftpPort)}
	initial := draft
	initial.host.ForwardRules = slices.Clone(host.ForwardRules)
	w.sshForm = sshEditor{sshHostDraft: draft, initial: initial, page: "connection", open: true}
}

func (w *Window) sshHostDrawer(c *ui.Context) {
	f := &w.sshForm
	if !f.open {
		return
	}
	title := i18n.Text("remote.addHost")
	if f.host.ID != "" {
		title = i18n.Text("remote.editHostTitle", "name", f.host.Name)
	}
	drawer := adaptiveDrawer(c, &f.open, title).Placement(ui.DrawerRight).MaskClosable(!f.busy).Keyboard(!f.busy).Closable(!f.busy)
	drawer.Footer(func() {
		showProbe := !f.appearanceOnly && f.host.HasSSH()
		align := layout.End()
		if showProbe {
			align = layout.Between()
		}
		ui.Row(c, func() {
			if showProbe {
				ui.Row(c, func() {
					if ui.Button(c, i18n.Text("remote.testConnection")).Small().Disabled(f.busy || !w.supportsSSH()).Clicked() {
						w.submitSSHHost("testSSHHost")
					}
					if f.host.ID != "" && ui.Button(c, i18n.Text("remote.connect")).Small().Disabled(f.busy || !w.supportsSSH()).Clicked() {
						id := f.host.ID
						w.closeSettings()
						w.runSSHEntry("ssh-tab:" + id)
					}
				}, layout.Middle(), layout.Gap(8), layout.Shrink(0))
			}
			ui.Row(c, func() {
				if ui.Button(c, i18n.Text("sidebar.cancel")).Small().Disabled(f.busy).Clicked() {
					*f = sshEditor{}
				}
				if ui.Button(c, i18n.Text("remote.save")).Small().Primary().Disabled(f.busy || !w.supportsSSH()).Clicked() {
					w.submitSSHHost("saveSSHHost")
				}
			}, layout.Middle(), layout.Gap(8), layout.Shrink(0))
		}, layout.Grow(1), layout.MinW(0), layout.Middle(), layout.Gap(8), align, layout.WrapItems())
	}).Body(func() {
		if f.probe != nil && !f.probe.stale {
			f.probe.draw(c)
		}
		message := f.message
		if f.busy && f.probe == nil {
			message = i18n.Text("remote.saving")
		}
		if message != "" {
			label := ui.Text(c, message).Secondary()
			if f.failed {
				label.Color(c.Theme.Error.Text)
			}
			ui.Div(c, layout.H(10))
		}
		if f.appearanceOnly {
			w.sshAppearanceSettings(c, &f.host)
			return
		}
		pages := []ui.Option{
			{Value: "connection", Label: i18n.Text("remote.connect")},
			{Value: "authentication", Label: i18n.Text("remote.authenticationTab")},
			{Value: "network", Label: i18n.Text("remote.network")},
			{Value: "portForwarding", Label: i18n.Text("remote.portForwarding")},
			{Value: "fileTransfer", Label: i18n.Text("remote.fileTransfer")},
		}
		category := i18n.Text("remote.hostSettingsCategory")
		segmentedTheme := c.ThemeFor(theme.CompSegmented)
		segment := segmentedTheme.Components.Segmented
		weight := text.Regular
		if segment.ItemFontWeight > 0 {
			weight = text.Weight(segment.ItemFontWeight)
		}
		style := c.TextStyle(segmentedTheme.FontSize, weight)
		needed := 2 * segment.TrackPadding
		for _, page := range pages {
			needed += text.Width(page.Label, style) + 2*segment.ItemPaddingInlineSM
		}
		available := drawerWidth.fit(c.Size().W) - 2*c.ThemeFor(theme.CompDrawer).Components.Drawer.Padding
		if available < needed {
			ui.Select(c, &f.page, pages).A11yLabel(category).Layout(layout.Fill()).Changed()
		} else {
			ui.Segmented(c, &f.page, pages).Size(ui.Small).A11yLabel(category).Changed()
		}
		ui.Div(c, layout.H(14))
		switch f.page {
		case "authentication":
			w.sshAuthSettings(c)
		case "network":
			w.sshNetworkSettings(c)
		case "portForwarding":
			w.sshForwardSettings(c)
		case "fileTransfer":
			w.sshFileSettings(c)
		default:
			w.sshConnectionSettings(c)
		}
	})
	if probe := f.probe; probe != nil && !probe.stale && !reflect.DeepEqual(probe.draft, f.sshHostDraft) {
		if f.busy {
			probe.stale = true
		} else {
			f.probe = nil
		}
		c.Invalidate()
	}
	dirty := !reflect.DeepEqual(f.sshHostDraft, f.initial) ||
		(f.forward != nil && f.forward.sshForwardFields != f.forward.initial)
	f.dismiss.finish(c, &f.open, drawer.Closed(), dirty)
	if !f.open {
		*f = sshEditor{}
		return
	}
	if f.confirmDelete {
		dialog := adaptiveModal(c, &f.confirmDelete, i18n.Text("remote.confirmDeleteHost"), confirmWidth).Danger().OkText(i18n.Text("remote.deleteHostConfirm")).CancelText(i18n.Text("remote.cancelDeleteHost"))
		scrollModalBody(c, dialog, true, func() { ui.Text(c, i18n.Text("remote.deleteHostBody", "name", f.host.Name)) })
		if dialog.Ok() {
			f.confirmDelete = false
			w.submitSSHHost("deleteSSHHost")
		}
	}
}

func (p *sshProbeStatus) draw(c *ui.Context) {
	title, role := i18n.Text("remote.testing"), a11y.RoleStatus
	color := c.Theme.TextSecondary
	glyph := lucide.CircleCheck
	pending := p.elapsed == 0 && p.detail == ""
	switch {
	case p.detail != "":
		title, _, _ = strings.Cut(p.detail, " · ")
		if end := strings.IndexAny(title, "。，\n"); end > 0 {
			title = title[:end]
		}
		if runes := []rune(title); len(runes) > 48 {
			title = string(runes[:48]) + "…"
		}
		role, color, glyph = a11y.RoleAlert, c.Theme.Error.Text, lucide.CircleAlert
	case !pending:
		title = i18n.Text("remote.connectionSuccess", "ms", max(1, p.elapsed.Round(time.Millisecond).Milliseconds()))
		color = c.Theme.Success.Text
	}
	ui.Column(c, func() {
		ui.Row(c, func() {
			if pending {
				ui.Spin(c).Indicator(lucide.LoaderCircle).IndicatorSize(14)
			} else {
				ui.Icon(c, glyph).Size(14).Color(color)
			}
			ui.Text(c, title).Color(color).Weight(text.Medium).Size(c.Theme.FontSizeSM).
				Layout(layout.Grow(1), layout.MinW(0))
		}, layout.Middle(), layout.Gap(8)).Semantics(role, title).A11y(func(node *a11y.Node) {
			node.Live = a11y.LivePolite
			if pending {
				node.States |= a11y.Busy
			}
		})
		if p.detail != "" {
			label := i18n.Text("remote.showDetails")
			if p.expanded {
				label = i18n.Text("remote.hideDetails")
			}
			if ui.Button(c, label).Small().Text().Layout(layout.Self(layout.AlignStart)).Clicked() {
				p.expanded = !p.expanded
				c.Invalidate()
			}
			if p.expanded {
				ui.Text(c, p.detail).Size(c.Theme.FontSizeSM).Secondary().Layout(layout.MinW(0))
			}
		}
	}, layout.PadVH(9, 12), layout.Gap(4), layout.MinW(0)).
		Bg(theme.Mix(c.Theme.BgContainer, color, .075)).
		Border(1, theme.Mix(c.Theme.BorderSecondary, color, .26)).Radius(c.Theme.RadiusSM)
	ui.Div(c, layout.H(12))
}

func sshDraftRow(c *ui.Context, title, description string, draw func()) {
	ui.Row(c, func() {
		ui.Column(c, func() {
			ui.Text(c, title).Weight(text.Medium)
			if description != "" {
				ui.Text(c, description).Size(12).Secondary()
			}
		}, layout.Grow(1), layout.MinW(0), layout.Gap(3))
		ui.Row(c, draw, layout.W(184), layout.Shrink(0), layout.End(), layout.Middle(), layout.Gap(5))
	}, layout.MinH(54), layout.PadVH(8, 12), layout.Middle(), layout.Gap(12))
}

func sshDraftCard(c *ui.Context, rows ...func()) {
	sshSettingsCard(c, func() {
		for i, row := range rows {
			if i > 0 {
				sshCardDivider(c)
			}
			row()
		}
	})
}

func sshInputRow(c *ui.Context, label, description, placeholder string, value *string, disabled, secret bool) func() {
	return func() {
		sshDraftRow(c, label, description, func() {
			input := ui.Input(c, value).A11yLabel(label).Placeholder(placeholder).Disabled(disabled).Layout(layout.Fill(), layout.MinW(0))
			if secret {
				input.Password()
			}
			input.Changed()
		})
	}
}

func (w *Window) sshConnectionSettings(c *ui.Context) {
	f, h := &w.sshForm, &w.sshForm.host
	locked := h.ID != ""
	rows := []func(){
		sshInputRow(c, i18n.Text("remote.name"), i18n.Text("remote.hostNameHint"), i18n.Text("remote.hostNameExample"), &h.Name, false, false),
		func() {
			sshDraftRow(c, i18n.Text("remote.address"), i18n.Text("remote.hostnameOrIP"), func() {
				ui.Input(c, &h.Host).A11yLabel(i18n.Text("remote.address")).Placeholder("host.example.org").Disabled(locked).Layout(layout.Grow(1), layout.MinW(0)).Changed()
				ui.Input(c, &f.port).A11yLabel(i18n.Text("remote.port")).Disabled(locked).Layout(layout.W(76), layout.Shrink(0)).Changed()
			})
		},
		sshInputRow(c, i18n.Text("remote.username"), i18n.Text("remote.remoteLoginUser"), i18n.Text("remote.username"), &h.User, locked, false),
		sshInputRow(c, i18n.Text("remote.defaultDirectory"), i18n.Text("remote.defaultDirectoryHint"), i18n.Text("remote.homeDirectoryExample"), &h.DefaultDir, false, false),
	}
	if locked {
		rows = append(rows, func() {
			ui.Row(c, func() {
				ui.Icon(c, lucide.Info).Size(14).Color(c.Theme.TextSecondary)
				ui.Text(c, i18n.Text("remote.hostIdentityHint")).
					Size(c.Theme.FontSizeSM).Secondary().Layout(layout.W(0), layout.Grow(1), layout.MinW(0))
			}, layout.MinW(0), layout.PadVH(10, 12), layout.AlignItems(layout.AlignStart), layout.Gap(8))
		})
	}
	sshDraftCard(c, rows...)
	ui.Div(c, layout.H(12))
	w.sshAppearanceSettings(c, h)
	if locked {
		ui.Column(c, func() {
			ui.Text(c, i18n.Text("remote.dangerZone")).Size(14).Weight(text.Medium)
			sshDraftCard(c, func() {
				sshDraftRow(c, i18n.Text("remote.deleteHostConfig"), i18n.Text("remote.deleteHostHint"), func() {
					if ui.Button(c, i18n.Text("remote.deleteHost")).Small().Primary().Ghost().Danger().Disabled(f.busy || !w.supportsSSH()).Clicked() {
						f.confirmDelete = true
					}
				})
			})
		}, layout.PadVH(16, 0), layout.Gap(8))
	}
}

func sshChoice(c *ui.Context, title, label string, items []ui.MenuItem, disabled bool) string {
	return dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick), func() {
		ui.Button(c, label).Small().Disabled(disabled).A11yLabel(title).IconRight(lucide.ChevronDown).Layout(layout.Fill())
	}).Clicked()
}

func (w *Window) sshAuthSettings(c *ui.Context) {
	f, h := &w.sshForm, &w.sshForm.host
	items := []ui.MenuItem{{Key: "agent", Label: "SSH Agent"}, {Key: "key", Label: i18n.Text("remote.privateKey")}, {Key: "password", Label: i18n.Text("remote.password")}, {Key: "interactive", Label: i18n.Text("remote.keyboardInteractive")}}
	var rows []func()
	rows = append(rows, func() {
		sshDraftRow(c, i18n.Text("remote.authenticationMethod"), i18n.Text("remote.authenticationHint"), func() {
			label := h.Auth
			for _, item := range items {
				if item.Key == h.Auth {
					label = item.Label
				}
			}
			if choice := sshChoice(c, i18n.Text("remote.authenticationMethod"), label, items, h.ID != ""); choice != "" {
				h.Auth = choice
			}
		})
	})
	if h.Auth == "key" || h.Auth == "interactive" {
		rows = append(rows, sshInputRow(c, i18n.Text("remote.privateKeyPath"), i18n.Text("remote.privateKeyPathHint"), i18n.Text("remote.choosePrivateKey"), &h.IdentityFile, h.ID != "", false))
	}
	if h.Auth != "agent" {
		rows = append(rows, sshInputRow(c, i18n.Text("remote.passwordOrPassphrase"), i18n.Text("remote.saveToKeychain"), i18n.Text("remote.blankKeepsValue"), &f.secret, false, true))
	}
	if h.Auth == "interactive" {
		rows = append(rows, sshInputRow(c, i18n.Text("remote.twoFactorAuthentication"), i18n.Text("remote.totpKeychain"), i18n.Text("remote.totpPrompt"), &f.totp, false, true))
	}
	sshDraftCard(c, rows...)
}

func (w *Window) sshNetworkSettings(c *ui.Context) {
	h := &w.sshForm.host
	sshDraftCard(c, func() {
		sshDraftRow(c, i18n.Text("remote.jumpHost"), i18n.Text("remote.jumpHostHint"), func() {
			items := []ui.MenuItem{{Key: "direct", Label: i18n.Text("remote.directConnection")}}
			label := i18n.Text("remote.directConnection")
			for _, host := range w.state.SSHHosts {
				if host.ID != h.ID {
					items = append(items, ui.MenuItem{Key: host.ID, Label: host.Name})
				}
				if host.ID == h.JumpID {
					label = host.Name
				}
			}
			if choice := sshChoice(c, i18n.Text("remote.jumpHost"), label, items, false); choice != "" {
				h.JumpID = choice
				if choice == "direct" {
					h.JumpID = ""
				}
			}
		})
	}, sshInputRow(c, i18n.Text("remote.socks5Proxy"), i18n.Text("remote.proxyAddressHint"), i18n.Text("remote.hostPort"), &h.SOCKS, false, false),
		func() {
			sshDraftRow(c, i18n.Text("remote.legacyCompatibility"), i18n.Text("remote.legacyCompatibilityHint"), func() { ui.Switch(c, &h.Legacy).A11yLabel(i18n.Text("remote.legacyCompatibility")).Changed() })
		},
		func() {
			sshDraftRow(c, i18n.Text("remote.keepAlive"), i18n.Text("remote.keepAliveHint"), func() {
				on := !h.DisableReconnect
				if ui.Switch(c, &on).A11yLabel(i18n.Text("remote.keepAlive")).Changed() {
					h.DisableReconnect = !on
				}
			})
		},
		func() {
			sshDraftRow(c, i18n.Text("remote.remoteShellIntegration"), i18n.Text("remote.remoteShellIntegrationHint"), func() {
				ui.Switch(c, &h.IntegrateShell).A11yLabel(i18n.Text("remote.remoteShellIntegration")).Changed()
			})
		},
	)
}

func (w *Window) sshForwardSettings(c *ui.Context) {
	f := &w.sshForm
	if len(f.host.ForwardRules) == 0 && f.forward == nil {
		sshSettingsEmpty(c, i18n.Text("remote.noForwardingRules"), nil)
	}
	var rows []func()
	for i, rule := range f.host.ForwardRules {
		rows = append(rows, func() {
			label := rule.BindHost
			if label == "" {
				label = "127.0.0.1"
			}
			sshDraftRow(c, fmt.Sprintf("%s  ·  %s:%d", rule.Kind, label, rule.BindPort), fmt.Sprintf("%s:%d", rule.TargetHost, rule.TargetPort), func() {
				if ui.Button(c, i18n.Text("remote.edit")).Small().Text().Clicked() {
					fields := sshForwardFields{rule: rule, bindPort: strconv.Itoa(rule.BindPort), targetPort: strconv.Itoa(rule.TargetPort)}
					f.forward = &sshForwardDraft{sshForwardFields: fields, initial: fields}
				}
				if ui.Button(c, i18n.Text("remote.remove")).Small().Text().Clicked() {
					f.host.ForwardRules = slices.Delete(f.host.ForwardRules, i, i+1)
					f.forward = nil
				}
			})
		})
	}
	if len(rows) != 0 {
		sshDraftCard(c, rows...)
	}
	if f.forward == nil {
		if ui.Button(c, i18n.Text("remote.addRule")).Icon(lucide.Plus).Small().Text().Clicked() {
			fields := sshForwardFields{rule: model.SSHForward{Kind: "L", BindHost: "127.0.0.1", Saved: true}}
			f.forward = &sshForwardDraft{sshForwardFields: fields, initial: fields}
		}
		return
	}
	draft := f.forward
	sshDraftCard(c, func() {
		sshDraftRow(c, i18n.Text("remote.forwardingType"), "", func() {
			if choice := sshChoice(c, i18n.Text("remote.forwardingType"), draft.rule.Kind, []ui.MenuItem{{Key: "L", Label: i18n.Text("remote.localForward")}, {Key: "R", Label: i18n.Text("remote.remoteForward")}, {Key: "D", Label: i18n.Text("remote.dynamicForward")}}, false); choice != "" {
				draft.rule.Kind = choice
			}
		})
	}, sshInputRow(c, i18n.Text("remote.listenAddress"), i18n.Text("remote.listenLocallyHint"), "127.0.0.1", &draft.rule.BindHost, false, false),
		sshInputRow(c, i18n.Text("remote.listenPort"), "", i18n.Text("remote.port"), &draft.bindPort, false, false))
	if draft.rule.Kind != "D" {
		sshDraftCard(c, sshInputRow(c, i18n.Text("remote.targetHost"), "", i18n.Text("remote.hostname"), &draft.rule.TargetHost, false, false), sshInputRow(c, i18n.Text("remote.targetPort"), "", i18n.Text("remote.port"), &draft.targetPort, false, false))
	}
	ui.Row(c, func() {
		if ui.Button(c, i18n.Text("remote.cancelRule")).Small().Text().Clicked() {
			f.forward = nil
		}
		if ui.Button(c, i18n.Text("remote.applyRule")).Small().Clicked() {
			f.applyForwardDraft()
		}
	}, layout.Middle(), layout.Gap(8))
}

func (f *sshEditor) applyForwardDraft() bool {
	if f.forward == nil {
		return true
	}
	rule := f.forward.rule
	rule.BindPort, _ = strconv.Atoi(strings.TrimSpace(f.forward.bindPort))
	rule.TargetPort, _ = strconv.Atoi(strings.TrimSpace(f.forward.targetPort))
	if rule.ID == "" {
		rule.ID = rand.Text()
	}
	if err := rule.Validate(); err != nil {
		f.message, f.failed = err.Error(), true
		return false
	}
	if i := slices.IndexFunc(f.host.ForwardRules, func(old model.SSHForward) bool { return old.ID == rule.ID }); i >= 0 {
		f.host.ForwardRules[i] = rule
	} else {
		f.host.ForwardRules = append(f.host.ForwardRules, rule)
	}
	f.forward = nil
	f.message, f.failed = "", false
	return true
}

func (w *Window) submitSSHHost(op string) {
	f := &w.sshForm
	if f.busy {
		return
	}
	if op == "saveSSHHost" && !f.applyForwardDraft() {
		return
	}
	host := f.host
	host.ForwardRules = slices.Clone(host.ForwardRules)
	host.Port, _ = strconv.Atoi(strings.TrimSpace(f.port))
	host.Name, host.Host, host.User = strings.TrimSpace(host.Name), strings.TrimSpace(host.Host), strings.TrimSpace(host.User)
	req := ipc.Control{Op: op, Name: host.ID}
	if f.appearanceOnly {
		req.Op = "saveSSHHostAppearance"
		req.SSHHost = model.SSHHost{ID: host.ID, Color: host.Color, Production: host.Production, TerminalScheme: host.TerminalScheme}
	} else if op != "deleteSSHHost" {
		if !host.HasSSH() && host.FileTransfer != nil {
			host.Port, host.Auth = 0, ""
		}
		if f.fileChanged || host.FileTransfer != nil {
			config := f.fileConfig
			config.Host, config.User = strings.TrimSpace(config.Host), strings.TrimSpace(config.User)
			config.TLSServerName = strings.TrimSpace(config.TLSServerName)
			if config.Protocol == model.FTP || config.Protocol == model.FTPS {
				config.Port, _ = strconv.Atoi(strings.TrimSpace(f.ftpPort))
				req.FTPSecret = f.ftpSecret
				if !host.HasSSH() {
					host.Port, host.Auth = 0, ""
				}
			}
			host.FileTransfer = &config
		}
		req.SSHHost, req.SSHSecret, req.SSHTOTP = host, f.secret, f.totp
	}
	f.busy, f.failed = true, false
	f.message, f.probe = "", nil
	if op == "testSSHHost" {
		draft := f.sshHostDraft
		draft.host.ForwardRules = slices.Clone(draft.host.ForwardRules)
		probe := &sshProbeStatus{draft: draft}
		f.probe = probe
		started := time.Now()
		w.sshSettingsRequest(req, 11*time.Second, func(_ ipc.Result, err error) {
			if f.probe != probe {
				return
			}
			f.busy = false
			if probe.stale || !reflect.DeepEqual(probe.draft, f.sshHostDraft) {
				f.probe = nil
			} else if err != nil {
				probe.detail = err.Error()
			} else {
				probe.elapsed = time.Since(started)
			}
		})
		return
	}
	w.sshSettingsRequest(req, 11*time.Second, func(_ ipc.Result, err error) {
		if !f.open || !f.busy {
			return
		}
		f.busy = false
		if err != nil {
			f.message, f.failed = err.Error(), true
			return
		}
		*f = sshEditor{}
	})
}
