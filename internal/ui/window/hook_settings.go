package window

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/acp"
	"github.com/tangoui/ohtty/internal/core/agenthook"
	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/hookconfig"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

type hookSettingsView struct {
	checked, checking, editing, testing bool
	updated                             bool
	other, advanced, codex, undo        bool
	agent                               string
	status                              map[agent.ID]hookconfig.AgentHookStatus
}

func (w *Window) checkAllHooks() {
	page := &w.hookPage
	if w.manager == nil || page.checking || page.editing {
		return
	}
	page.checked = true
	config, err := w.hookConfig()
	if err != nil {
		w.settingsError = err.Error()
		return
	}
	page.checking = true
	go func() {
		status := make(map[agent.ID]hookconfig.AgentHookStatus)
		for _, item := range agent.Catalog() {
			if agenthook.TestPayload(string(item.ID)) != "" {
				status[item.ID] = config.AgentStatus(string(item.ID))
			}
		}
		w.post(func() {
			page.status, page.checking = status, false
		})
	}()
}

func (w *Window) hookSettings(c *ui.Context) {
	page := &w.hookPage
	if !page.checked {
		w.checkAllHooks()
	}
	ui.Row(c, func() {
		ui.Text(c, i18n.Text("settings.hooks.title")).Size(16).Weight(text.Semibold).Layout(layout.Grow(1))
		if ui.Button(c, i18n.Text("hooks.checkAll")).Icon(lucide.RefreshCw).Small().Disabled(page.checking || page.editing).Clicked() {
			w.checkAllHooks()
		}
	}, layout.Middle(), layout.Gap(8))
	if page.updated {
		ui.Text(c, i18n.Text("hooks.updated")).Color(c.Theme.Success.Text)
	}
	settingsGroup(c, "",
		func() {
			settingsRow(c, i18n.Text("settings.hooks.mode"), i18n.Text("settings.hooks.modeHelp"), func() {
				mode := string(w.agentHookMode)
				if ui.Segmented(c, &mode, []ui.Option{
					{Value: string(model.AgentHooksPerLaunch), Label: i18n.Text("hooks.perLaunch")},
					{Value: string(model.AgentHooksGlobal), Label: i18n.Text("settings.hooks.global")},
				}).Size(ui.Small).A11yLabel(i18n.Text("settings.hooks.mode")).Changed() {
					w.agentHookMode = model.AgentHookMode(mode)
					w.queueSettingsSave()
				}
			})
		},
	)
	cache := w.agentPickerInventory["local"]
	var installed, other []agent.Descriptor
	available := make(map[agent.ID]bool, len(cache.Agents))
	for _, item := range cache.Agents {
		available[item.Tool.ID] = item.Selected().Path != ""
	}
	for _, item := range agent.Catalog() {
		if item.ID == "claude-agent-teams" {
			continue // The Teams launch mode shares Claude Code's hook configuration.
		}
		if available[item.ID] {
			installed = append(installed, item)
		} else {
			other = append(other, item)
		}
	}
	switch {
	case w.client == nil:
		ui.Text(c, i18n.Text("picker.backendDisconnected")).Secondary()
	case len(cache.Agents) == 0 || cache.Refreshing && len(installed) == 0:
		ui.Text(c, i18n.Text("agentTools.searching")).Secondary()
	case len(installed) == 0:
		ui.Text(c, i18n.Text("hooks.noAgents")).Secondary()
	}
	w.hookCard(c, installed, true)
	if len(cache.Agents) > 0 && len(other) > 0 {
		hookDisclosure(c, i18n.Text("hooks.other"), &page.other, func() {
			w.hookCard(c, other, false)
		})
	}
	hookDisclosure(c, i18n.Text("hooks.advanced"), &page.advanced, func() {
		settingsGroup(c, "", func() {
			settingsRow(c, i18n.Text("settings.hooks.approvalPatterns"), i18n.Text("settings.hooks.approvalPatternsHelp"), func() {
				patterns := strings.Join(w.notificationSettings.ApprovalPatterns, " | ")
				if ui.Input(c, &patterns).A11yLabel(i18n.Text("settings.hooks.approvalPatternsLabel")).Layout(layout.W(180)).Changed() {
					var items []string
					for part := range strings.SplitSeq(patterns, "|") {
						if part = strings.TrimSpace(part); part != "" {
							items = append(items, part)
						}
					}
					w.notificationSettings.ApprovalPatterns = items
				}
			})
		})
	})
}

func hookDisclosure(c *ui.Context, label string, open *bool, body func()) {
	ui.Column(c, func() {
		glyph := lucide.ChevronRight
		if *open {
			glyph = lucide.ChevronDown
		}
		if ui.Button(c, label).Icon(glyph).Small().Text().Clicked() {
			*open = !*open
		}
		if *open {
			body()
		}
	}, layout.Stretch(), layout.Gap(6))
}

func (w *Window) hookCard(c *ui.Context, rows []agent.Descriptor, installed bool) {
	if len(rows) == 0 {
		return
	}
	badges, source, status := float32(169), float32(135), float32(105)
	compact := c.Size().W < 1000
	if compact {
		badges, source, status = 80, 99, 80
	}
	cols := []layout.Option{layout.Grow(1), layout.W(badges), layout.W(source), layout.W(status), layout.W(32)}
	line := func(inline func(int)) {
		ui.Row(c, func() {
			for i, width := range cols {
				ui.Column(c, func() { inline(i) }, width, layout.MinW(0))
			}
		}, layout.Middle(), layout.PadVH(6, 12), layout.Gap(8), layout.MinH(44))
	}
	headings := []string{"hooks.agent", "hooks.alerts", "hooks.source", "hooks.status", "hooks.actions"}
	ui.Column(c, func() {
		line(func(i int) {
			if i == len(headings)-1 {
				ui.Tooltip(c, i18n.Text(headings[i]), func() {
					ui.Icon(c, lucide.Ellipsis).Size(14).Color(c.Theme.TextTertiary)
				})
			} else {
				ui.Text(c, i18n.Text(headings[i])).Size(11).Weight(text.Medium).Secondary()
			}
		})
		for _, item := range rows {
			ui.Key(c, string(item.ID), func() {
				pickerDivider(c)
				managed := agenthook.TestPayload(string(item.ID)) != ""
				hookStatus := w.hookPage.status[item.ID]
				line(func(i int) {
					switch i {
					case 0:
						ui.Row(c, func() {
							agentBadge(c, item.ID, 22)
							ui.Text(c, item.Name).Size(13).Weight(text.Medium).NoWrap().Ellipsis().Layout(layout.MinW(0))
						}, layout.Middle(), layout.Gap(8))
					case 1:
						w.hookBadges(c, item.ID, compact)
					case 2:
						w.hookSources(c, item.ID, managed, hookStatus.State)
					case 3:
						hookStatusCell(c, hookStatus, managed)
					case 4:
						if managed && (installed || hookStatus.State != hookconfig.HookNotInstalled) {
							w.hookActions(c, item, installed, hookStatus.State)
						}
					}
				})
				if item.ID == "codex" && w.hookPage.codex {
					w.codexHookSettings(c)
				}
			})
		}
	}, layout.Stretch()).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(10).Clip()
}

func (w *Window) hookBadges(c *ui.Context, id agent.ID, compact bool) {
	managed := agenthook.TestPayload(string(id)) != ""
	alerts, _ := agenthook.HookAlerts(string(id))
	approval, answer := managed && alerts.Approval, alerts.Answer
	status := agenthook.ReportsStatus(string(id))
	if status {
		managed, approval, answer = true, true, true
	}
	ui.Row(c, func() {
		for _, badge := range []struct {
			key, detail string
			supported   bool
			icon        *icon.Icon
		}{
			{"hooks.doneBadge", "hooks.screenDone", managed, lucide.Check},
			{"hooks.approvalBadge", "hooks.screenApproval", approval, lucide.ShieldCheck},
			{"hooks.answerBadge", "hooks.noAnswer", answer, lucide.MessageCircle},
		} {
			label := i18n.Text(badge.key)
			tip := label
			if !badge.supported {
				if badge.key == "hooks.approvalBadge" && managed {
					badge.detail = "hooks.noApprovalHook"
				}
				tip += " · " + i18n.Text(badge.detail)
			} else if status {
				tip += " · " + i18n.Text("hooks.statusSequence")
			} else if id == "codex" && badge.key == "hooks.approvalBadge" {
				tip += " · " + i18n.Text("hooks.codexApproval")
			}
			ui.Tooltip(c, tip, func() {
				if compact {
					ui.Div(c).Semantics(a11y.RoleText, tip).Body(func() {
						ui.Tag(c, "").Icon(badge.icon).Color("secondary").Size(ui.Small).Disabled(!badge.supported)
					})
				} else {
					ui.Tag(c, label).Color("secondary").Size(ui.Small).Disabled(!badge.supported)
				}
			}).Arrow(true)
		}
	}, layout.Gap(3), layout.Middle())
}

func (w *Window) hookSources(c *ui.Context, id agent.ID, managed bool, state hookconfig.AgentHookState) {
	var sources []string
	switch {
	case (id == "claude" || id == "codex") && w.agentHookMode == model.AgentHooksPerLaunch:
		sources = append(sources, "hooks.perLaunch")
	}
	if managed && (state == hookconfig.HookInstalled || state == hookconfig.HookNeedsUpdate || state == hookconfig.HookMissingTarget) {
		sources = append(sources, "settings.hooks.global")
	}
	if agenthook.ReportsStatus(string(id)) {
		sources = append(sources, "hooks.statusSource")
	}
	if acp.Supports(id) {
		sources = append(sources, "hooks.acp")
	}
	if len(sources) == 0 {
		sources = append(sources, "hooks.screen")
	}
	for _, key := range sources {
		ui.Text(c, i18n.Text(key)).Size(11).Secondary()
	}
}

func hookStatusCell(c *ui.Context, status hookconfig.AgentHookStatus, managed bool) {
	key := "hooks.status." + string(status.State)
	switch {
	case !managed:
		key = "hooks.noGlobalHook"
	case status.State == "":
		key = "hooks.checking"
	}
	label := i18n.Text(key)
	tone := c.Theme.TextSecondary
	switch status.State {
	case hookconfig.HookInstalled:
		tone = c.Theme.Success.Text
	case hookconfig.HookNeedsUpdate, hookconfig.HookRewritten, hookconfig.HookMissingTarget, hookconfig.HookCheckFailed:
		tone = c.Theme.Warning.Text
	}
	ui.Tooltip(c, strings.TrimSuffix(label+" · "+status.Detail, " · "), func() {
		ui.Text(c, label).Size(11).Color(tone)
	}).Arrow(true)
}

func (w *Window) hookActions(c *ui.Context, item agent.Descriptor, installed bool, state hookconfig.AgentHookState) {
	page := &w.hookPage
	items := []ui.MenuItem{
		{Key: "install", Label: i18n.Text("settings.hooks.previewInstall"), Icon: lucide.Download, Disabled: !installed || page.editing || page.checking || state == hookconfig.HookInstalled},
		{Key: "remove", Label: i18n.Text("settings.hooks.previewRemove"), Icon: lucide.Trash2, Disabled: page.editing || page.checking || state == hookconfig.HookNotInstalled},
		{Key: "test", Label: i18n.Text("hooks.sendTest"), Icon: lucide.Bell, Disabled: w.client == nil || !installed || page.testing},
	}
	if item.ID == "codex" && installed {
		items = append(items, ui.MenuItem{Divider: true}, ui.MenuItem{Key: "trust", Label: i18n.Text("settings.hooks.trustCodex"), Icon: lucide.ShieldCheck})
	}
	label := i18n.Text("hooks.agentActions", "agent", item.Name)
	menu := dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick).Placement(ui.BottomEnd), func() {
		ui.IconButton(c, lucide.Ellipsis, label).Size(28, 16)
	})
	switch menu.Clicked() {
	case "install":
		w.previewHooks(string(item.ID), false)
	case "remove":
		w.previewHooks(string(item.ID), true)
	case "test":
		w.sendHookTest(item.ID)
	case "trust":
		page.codex = !page.codex
	}
}

func (w *Window) codexHookSettings(c *ui.Context) {
	enabled := w.state.Settings.CodexHookConsent != ""
	settingsRow(c, i18n.Text("settings.hooks.trustCodex"), i18n.Text("settings.hooks.trustCodexHelp"), func() {
		if enabled {
			if ui.Button(c, i18n.Text("settings.hooks.turnOff")).Small().Clicked() {
				w.call(ipc.Control{Op: "codexHookTrust"}, nil)
			}
		} else if ui.Button(c, i18n.Text("settings.hooks.previewEnable")).Small().Clicked() {
			w.call(ipc.Control{Op: "codexHookPreview", Dir: w.defaultDirectory()}, func(result ipc.Result) {
				w.codexHookPreview, w.codexHookPreviewOpen = result, true
			})
		}
	})
}

func (w *Window) sendHookTest(id agent.ID) {
	session := w.view.session
	if w.state.Session(session) == nil {
		session = ""
	}
	config, err := w.hookConfig()
	if err != nil {
		w.settingsError = err.Error()
		return
	}
	w.hookPage.updated = false
	w.hookPage.testing = true
	w.settingsError = ""
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, config.Executable, "notify", string(id), "--test", agenthook.TestPayload(string(id)))
		cmd.Env = append(envscrub.Environ(), "OHTTY_IPC_ENDPOINT="+config.Root, "OHTTY_SESSION_ID="+session)
		out, err := cmd.CombinedOutput()
		w.post(func() {
			w.hookPage.testing = false
			if err != nil {
				detail := string(bytes.TrimSpace(out))
				if detail == "" {
					detail = err.Error()
				}
				w.settingsError = i18n.Text("hooks.testFailed", "detail", detail)
			} else {
				w.settingsError = i18n.Text("hooks.testSent")
			}
		})
	}()
}
