package window

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

type settingsSection struct {
	id   string
	icon *icon.Icon
}

const (
	generalSection    = "general"
	appearanceSection = "appearance"
	alertsSection     = "alerts"
	hooksSection      = "hooks"
	shortcutsSection  = "shortcuts"
	aboutSection      = "about"
	agentToolsSection = "agentTools"
	aiControlSection  = "aiControl"
	hostsSection      = "hosts"
	knownHostsSection = "knownHosts"
)

var settingsSections = []settingsSection{
	{generalSection, lucide.Settings2}, {appearanceSection, lucide.Palette}, {alertsSection, lucide.Bell},
	{hooksSection, lucide.Code}, {shortcutsSection, lucide.Keyboard}, {aboutSection, lucide.Info},
	{agentToolsSection, lucide.Terminal}, {aiControlSection, lucide.Shield},
}

var remoteSettingsSections = []settingsSection{{hostsSection, lucide.Server}, {knownHostsSection, lucide.KeyRound}}

func settingsSectionTitle(id string) string {
	return i18n.Text("settings.section." + id)
}

func (w *Window) openSettingsSection(section string) {
	if !w.settingsOpen {
		w.openSettings()
	}
	w.settingsSection = section
	if section == permissionsSection {
		w.refreshPermissionStatus()
	}
	if section == knownHostsSection {
		w.sshSettings.knownLoaded = false
	}
	w.invalidate()
}

func (w *Window) closeSettings() {
	w.flushSettingsSave()
	w.settingsOpen = false
	w.agentTools.returnPicker = nil
	w.settingsSearch = ""
	w.sshForm = sshEditor{}
	w.sshSettings.importOpen = false
	w.focusPending = true
	w.invalidate()
}

func (w *Window) shortcutSettings(c *ui.Context) {
	type shortcut struct{ name, help, keys string }
	groups := []struct {
		name  string
		items []shortcut
	}{
		{i18n.Text("settings.shortcut.windowSession"), []shortcut{
			{i18n.Text("settings.shortcut.newSession"), i18n.Text("settings.shortcut.newSessionHelp"), "⌘ N"},
			{i18n.Text("settings.shortcut.newWindow"), i18n.Text("settings.shortcut.newWindowHelp"), "⌘ ⇧ N"},
			{i18n.Text("settings.shortcut.commandPalette"), i18n.Text("settings.shortcut.commandPaletteHelp"), "⌘ K"},
			{i18n.Text("settings.shortcut.toggleSidebar"), i18n.Text("settings.shortcut.toggleSidebarHelp"), "⌘ B"},
			{i18n.Text("settings.title"), i18n.Text("settings.shortcut.settingsHelp"), "⌘ ,"},
			{i18n.Text("settings.search"), i18n.Text("settings.shortcut.searchHelp"), "⌘ F"},
		}},
		{i18n.Text("settings.tabs"), []shortcut{
			{i18n.Text("settings.shortcut.newTab"), newTabActionHelp(w.newTabAction), "⌘ T"},
			{i18n.Text("settings.shortcut.tabByPosition"), i18n.Text("settings.shortcut.tabByPositionHelp"), "⌘ 1–9"},
			{i18n.Text("settings.shortcut.previousTab"), i18n.Text("settings.shortcut.previousTabHelp"), "⌘ ⇧ ["},
			{i18n.Text("settings.shortcut.nextTab"), i18n.Text("settings.shortcut.nextTabHelp"), "⌘ ⇧ ]"},
			{i18n.Text("settings.shortcut.lastTab"), i18n.Text("settings.shortcut.lastTabHelp"), "Ctrl Tab"},
			{i18n.Text("settings.shortcut.closeTab"), i18n.Text("settings.shortcut.closeTabHelp"), "⌘ ⇧ W"},
		}},
		{i18n.Text("settings.shortcut.panes"), []shortcut{
			{i18n.Text("settings.shortcut.splitHorizontal"), i18n.Text("settings.shortcut.splitVerticalHelp"), "⌘ D"},
			{i18n.Text("settings.shortcut.splitVertical"), i18n.Text("settings.shortcut.splitVerticalHelp"), "⌘ ⇧ D"},
			{i18n.Text("settings.shortcut.focusPosition"), i18n.Text("settings.shortcut.focusPositionHelp"), "⌘ ⌥ 1–9"},
			{i18n.Text("settings.shortcut.cyclePane"), i18n.Text("settings.shortcut.cyclePaneHelp"), "⌘ ⌥ ←/→"},
			{i18n.Text("settings.shortcut.maximizePane"), i18n.Text("settings.shortcut.maximizePaneHelp"), "⌘ ⇧ ↵"},
			{i18n.Text("settings.shortcut.closePane"), i18n.Text("settings.shortcut.closePaneHelp"), "⌘ W"},
		}},
		{i18n.Text("settings.shortcut.view"), []shortcut{
			{i18n.Text("settings.shortcut.openFiles"), i18n.Text("settings.shortcut.openFilesHelp"), "⌘ ⇧ E"},
			{i18n.Text("settings.shortcut.openGit"), i18n.Text("settings.shortcut.openGitHelp"), "⌘ ⇧ G"},
			{i18n.Text("settings.shortcut.findTerminalOutput"), i18n.Text("settings.shortcut.findTerminalOutputHelp"), "⌘ F"},
		}},
		{i18n.Text("settings.shortcut.files"), []shortcut{
			{i18n.Text("settings.shortcut.toggleDirectory"), i18n.Text("settings.shortcut.toggleDirectoryHelp"), "←/→"},
			{i18n.Text("settings.shortcut.openFile"), i18n.Text("settings.shortcut.openFileHelp"), "Space"},
			{i18n.Text("settings.shortcut.rename"), i18n.Text("settings.shortcut.renameHelp"), "↵"},
			{i18n.Text("settings.shortcut.absolutePath"), i18n.Text("settings.shortcut.absolutePathHelp"), "⌘ ⌥ C"},
			{i18n.Text("settings.shortcut.relativePath"), i18n.Text("settings.shortcut.relativePathHelp"), "⌘ ⌥ ⇧ C"},
			{i18n.Text("settings.shortcut.findInFolder"), i18n.Text("settings.shortcut.findInFolderHelp"), "⌘ ⇧ F"},
			{i18n.Text("settings.shortcut.trash"), i18n.Text("settings.shortcut.trashHelp"), "⌘ ⌫"},
			{i18n.Text("settings.shortcut.fileMenu"), i18n.Text("settings.shortcut.fileMenuHelp"), "⇧ F10"},
			{i18n.Text("settings.shortcut.zoomIn"), i18n.Text("settings.shortcut.zoomInHelp"), "⌘ +"},
			{i18n.Text("settings.shortcut.zoomOut"), i18n.Text("settings.shortcut.zoomOutHelp"), "⌘ −"},
		}},
	}
	for _, group := range groups {
		rows := make([]func(), 0, len(group.items))
		for _, item := range group.items {
			rows = append(rows, func() {
				settingsRow(c, item.name, item.help, func() {
					ui.Row(c, func() {
						for _, key := range strings.Fields(item.keys) {
							ui.Kbd(c, key)
						}
					}, layout.Gap(4), layout.Middle())
				})
			})
		}
		settingsGroup(c, group.name, rows...)
	}
}

func (w *Window) settingsWorkspace(c *ui.Context) {
	split := paneSplit{name: i18n.Text("settings.navigationWidth"), windowSized: true, firstMin: 180, secondMin: 480,
		initial: 240, preferred: w.pageSplit("settings"),
		commit: func(value float32) { w.setPageSplit("settings", value) }}
	split.body(c, func() {
		ui.Column(c, func() {
			ui.Row(c, func() {}, layout.H(workspaceTitleHeight))
			if ui.Button(c, i18n.Text("settings.back")).Icon(lucide.ArrowLeft).Text().Small().Clicked() {
				w.closeSettings()
			}
			search := ui.Input(c, &w.settingsSearch).Prefix(lucide.Search).SuffixText("⌘F").
				Placeholder(i18n.Text("settings.search")).A11yLabel(i18n.Text("settings.search"))
			search.Changed()
			if w.settingsSearchFocus {
				search.Focus()
				w.settingsSearchFocus = false
			}
			w.settingsNavigationGroup(c, i18n.Text("settings.app"), applicationSettingsSections())
			w.settingsNavigationGroup(c, i18n.Text("settings.remote"), remoteSettingsSections)
		}, layout.Fill(), layout.PadVH(0, 12), layout.Gap(5))
	}, func() {
		ui.Column(c, func() {
			ui.Row(c, func() {
				ui.Text(c, i18n.Text("settings.breadcrumb", "section", settingsSectionTitle(w.settingsSection))).Size(c.Theme.FontSizeSM).Secondary()
			}, layout.H(42), layout.Middle(), layout.PadVH(0, 22))
			ui.Scroll(c, func() {
				ui.Row(c, func() {
					ui.Column(c, func() {
						w.settingsContent(c)
						if w.settingsError != "" {
							ui.Text(c, w.settingsError).Secondary()
						}
					}, layout.Fill(), layout.MaxW(settingsWidth.fit(c.Size().W)), layout.MinW(0), layout.Gap(18))
				}, layout.Fill(), layout.Center(), layout.PadVH(18, 22))
			}, layout.Fill(), layout.MinH(0), layout.MinW(0))
		}, layout.Fill(), layout.MinW(0), layout.MinH(0), layout.Margin(geom.Insets{Top: 8, Right: 8, Bottom: 8})).
			Bg(workspaceCard(c.Theme)).Border(1, c.Theme.BorderSecondary).Radius(10).Clip()
	})
	if w.settingsSection == hostsSection {
		w.sshHostDrawer(c)
		w.sshImportDrawer(c)
	}
	w.queueSettingsSave()
}

func (w *Window) settingsNavigationGroup(c *ui.Context, label string, sections []settingsSection) {
	query := strings.ToLower(strings.TrimSpace(w.settingsSearch))
	shown := false
	for _, section := range sections {
		title := settingsSectionTitle(section.id)
		if !strings.Contains(strings.ToLower(title), query) {
			continue
		}
		if !shown {
			ui.Text(c, label).Size(c.Theme.FontSizeSM).Secondary().Layout(layout.Margin(geom.Insets{Left: 8, Top: 12, Bottom: 3}))
			shown = true
		}
		button := ui.Row(c, func() {
			ui.Icon(c, section.icon).Size(16).Color(c.Theme.TextSecondary)
			ui.Text(c, title).NoWrap().Ellipsis().Layout(layout.MinW(0))
		}, layout.H(34), layout.PadVH(0, 8), layout.Gap(8), layout.Middle()).Radius(c.Theme.RadiusSM).
			Semantics(a11y.RoleButton, i18n.Text("settings.navigationItem", "section", title))
		action := button.Focusable(input.CursorPointer)
		if section.id == w.settingsSection {
			button.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
		} else if action.Hovered {
			button.Bg(c.Theme.ItemHoverBg)
		}
		if action.FocusVisible {
			button.Border(1, c.Theme.FocusRing)
		}
		if action.Clicked {
			w.openSettingsSection(section.id)
			w.settingsSearch = ""
			c.Invalidate()
		}
	}
}

func (w *Window) queueSettingsSave() {
	next := w.state.Settings
	next.DefaultDir = strings.TrimSpace(w.defaultDir)
	next.StartAtLogin = w.startAtLogin
	if w.newTabAction != next.NewTabBehavior() {
		next.NewTabAction = w.newTabAction
	}
	next.Notifications = w.notificationSettings
	next.GitCommitAI = w.gitCommitAI
	next.AgentHookMode = w.agentHookMode
	next.DisableHistory = !w.saveTerminalHistory
	next.RestoreCommands = w.restoreCommands
	next.ExcludeRestore = nil
	for value := range strings.SplitSeq(w.restoreExclusions, ",") {
		if value = strings.TrimSpace(value); value != "" {
			next.ExcludeRestore = append(next.ExcludeRestore, value)
		}
	}
	w.queueSettingsWrite(next)
}

func (w *Window) queueSettingsWrite(next model.Settings) {
	next = (model.State{Settings: next}).Clone().Settings
	if reflect.DeepEqual(next, w.settingsLastEdit) && (w.settingsPending != nil || w.settingsSaving || reflect.DeepEqual(next, w.state.Settings)) {
		return
	}
	w.settingsLastEdit = next
	w.settingsPending = &next
	if w.settingsSaveTimer != nil {
		w.settingsSaveTimer.Stop()
	}
	if w.ctx != nil {
		w.settingsSaveTimer = time.AfterFunc(250*time.Millisecond, func() { w.post(w.flushSettingsSave) })
	}
}

func (w *Window) flushSettingsSave() {
	if w.settingsSaving || w.settingsPending == nil {
		return
	}
	if w.client == nil {
		w.settingsError = i18n.Text("settings.disconnected")
		return
	}
	settings, remote := *w.settingsPending, w.client
	w.settingsPending, w.settingsSaving = nil, true
	revision := w.state.Revision
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, ipc.Control{Op: "settings", Revision: &revision, Settings: settings}, &result)
		w.post(func() {
			w.settingsSaving = false
			if err != nil {
				w.settingsError = i18n.Text("settings.saveFailed", "error", err)
			} else {
				w.settingsError = ""
				if result.State != nil && w.client == remote {
					w.update(*result.State)
				}
			}
			w.flushSettingsSave()
		})
	}()
}

func settingsGroup(c *ui.Context, title string, rows ...func()) {
	ui.Column(c, func() {
		if title != "" {
			ui.Text(c, title).Size(16).Weight(text.Medium)
		}
		ui.Column(c, func() {
			for i, row := range rows {
				if i != 0 {
					ui.Row(c, func() {}, layout.H(1)).Bg(c.Theme.BorderSecondary)
				}
				row()
			}
		}, layout.Fill()).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(9).Clip()
	}, layout.Gap(8))
}

func settingsRow(c *ui.Context, title, help string, control func()) {
	ui.Row(c, func() {
		ui.Column(c, func() {
			ui.Text(c, title).Weight(text.Medium)
			ui.Text(c, help).Size(c.Theme.FontSizeSM).Secondary()
		}, layout.Grow(1), layout.MinW(0), layout.Gap(3))
		control()
	}, layout.MinH(56), layout.PadVH(9, 16), layout.Middle(), layout.Gap(12))
}

func (w *Window) settingsContent(c *ui.Context) {
	switch w.settingsSection {
	case permissionsSection:
		w.permissionSettings(c)
	case appearanceSection:
		w.appearanceSettings(c)
	case alertsSection:
		w.alertSettings(c)
	case hooksSection:
		w.hookSettings(c)
	case agentToolsSection:
		w.agentToolSettings(c)
	case aiControlSection:
		w.aiControlSettings(c)
	case shortcutsSection:
		w.shortcutSettings(c)
	case hostsSection:
		w.sshHostSettings(c)
	case knownHostsSection:
		w.sshKnownSettings(c)
	case aboutSection:
		settingsGroup(c, "ohtty",
			func() {
				settingsRow(c, i18n.Text("settings.about.version"), "", func() { ui.Text(c, w.appVersion()).Secondary() })
			},
			func() {
				settingsRow(c, i18n.Text("settings.about.docs"), i18n.Text("settings.about.docsHelp"), func() {
					if ui.Button(c, i18n.Text("settings.about.openDocs")).Small().Text().Clicked() {
						w.openUpdateURL(documentationURL)
					}
				})
			},
			func() {
				settingsRow(c, i18n.Text("settings.about.repo"), i18n.Text("settings.about.repoHelp"), func() {
					if ui.Button(c, "★ Star").Small().A11yLabel(i18n.Text("settings.about.star")).Clicked() {
						w.openProjectPage("")
					}
				})
			},
		)
		w.legacyEntrySettings(c)
	default:
		w.languageSettings(c)
		settingsGroup(c, i18n.Text("settings.startup"),
			func() {
				settingsRow(c, i18n.Text("settings.login"), i18n.Text("settings.loginHelp"), func() {
					ui.Switch(c, &w.startAtLogin).A11yLabel(i18n.Text("settings.login")).Disabled(runtime.GOOS != "darwin").Changed()
				})
			},
			func() {
				settingsRow(c, i18n.Text("settings.defaultDirectory"), i18n.Text("settings.defaultDirectoryHelp"), func() {
					ui.Input(c, &w.defaultDir).A11yLabel(i18n.Text("settings.newSessionDirectory")).Placeholder(i18n.Text("settings.homeDirectory")).
						Layout(layout.W(180), layout.MinW(80)).Changed()
				})
			},
		)
		settingsGroup(c, i18n.Text("settings.tabs"), func() {
			settingsRow(c, i18n.Text("settings.newTabAction"), newTabActionHelp(w.newTabAction), func() {
				label := i18n.Text("settings.newTabAction")
				items := []ui.MenuItem{
					{Key: string(model.NewTabShell), Label: i18n.Text("settings.newTabShell")},
					{Key: string(model.NewTabPicker), Label: i18n.Text("settings.newTabPicker")},
					{Key: string(model.NewTabRepeat), Label: i18n.Text("settings.newTabRepeat")},
				}
				if selected := dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick), func() {
					for _, item := range items {
						if item.Key == string(w.newTabAction) {
							ui.Button(c, item.Label).Small().A11yLabel(label)
							break
						}
					}
				}).Clicked(); selected != "" {
					w.newTabAction = model.NewTabAction(selected)
				}
			})
		})
		w.gitCommitAISettings(c)
		w.terminalRecoverySettings(c)
		w.updateSettings(c)
	}
}

func (w *Window) terminalRecoverySettings(c *ui.Context) {
	settingsGroup(c, i18n.Text("settings.recovery"),
		func() {
			settingsRow(c, i18n.Text("settings.saveHistory"), i18n.Text("settings.saveHistoryHelp"), func() {
				ui.Switch(c, &w.saveTerminalHistory).A11yLabel(i18n.Text("settings.saveHistory")).Changed()
			})
		},
		func() {
			settingsRow(c, i18n.Text("settings.savedHistory"), w.terminalHistoryMessage, func() {
				if ui.Button(c, i18n.Text("settings.clearSavedHistory")).Small().Danger().Disabled(w.client == nil).Clicked() {
					w.clearTerminalHistory = true
				}
			})
		},
		func() {
			settingsRow(c, i18n.Text("settings.restoreCommands"), i18n.Text("settings.restoreCommandsHelp"), func() {
				labels := map[string]string{"": i18n.Text("settings.restoreShellAndAgent"), "all": i18n.Text("settings.restoreAll"), "ask": i18n.Text("settings.restoreAsk")}
				items := []ui.MenuItem{{Key: "agents", Label: labels[""]}, {Key: "all", Label: labels["all"]}, {Key: "ask", Label: labels["ask"]}}
				choice := dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick), func() {
					ui.Button(c, labels[w.restoreCommands]).Small().A11yLabel(i18n.Text("settings.restoreCommands"))
				}).Clicked()
				if choice == "agents" {
					w.restoreCommands = ""
				} else if choice != "" {
					w.restoreCommands = choice
				}
			})
		},
		func() {
			settingsRow(c, i18n.Text("settings.skipRestore"), i18n.Text("settings.skipRestoreHelp"), func() {
				ui.Input(c, &w.restoreExclusions).A11yLabel(i18n.Text("settings.skipRestore")).Layout(layout.W(180), layout.MinW(80)).Changed()
			})
		},
	)
	dialog := adaptiveModal(c, &w.clearTerminalHistory, i18n.Text("settings.clearHistoryTitle"), confirmWidth).OkText(i18n.Text("settings.clearHistory")).CancelText(i18n.Text("settings.cancel")).Danger()
	scrollModalBody(c, dialog, true, func() { ui.Text(c, i18n.Text("settings.clearHistoryHelp")) })
	if dialog.Ok() {
		w.clearTerminalHistory = false
		if remote := w.client; remote != nil {
			go func() {
				ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
				defer cancel()
				err := remote.Call(ctx, ipc.Control{Op: "clearHistory"}, nil)
				w.post(func() {
					w.terminalHistoryMessage = i18n.Text("settings.cleared")
					if err != nil {
						w.terminalHistoryMessage = err.Error()
					}
				})
			}()
		}
		c.Invalidate()
	}
}

func (w *Window) appearanceSettings(c *ui.Context) {
	w.drawAppearanceSettings(c)
}

func (w *Window) alertSettings(c *ui.Context) {
	settings := &w.notificationSettings
	enabled, sound := !settings.Disabled, !settings.Silent
	settingsGroup(c, i18n.Text("settings.notifications.system"),
		func() {
			settingsRow(c, i18n.Text("settings.notifications.system"), i18n.Text("settings.notifications.systemHelp"), func() {
				if ui.Switch(c, &enabled).A11yLabel(i18n.Text("settings.notifications.system")).Changed() {
					settings.Disabled = !enabled
				}
			})
		},
		func() {
			settingsRow(c, i18n.Text("settings.notifications.sound"), i18n.Text("settings.notifications.soundHelp"), func() {
				if ui.Switch(c, &sound).A11yLabel(i18n.Text("settings.notifications.sound")).Changed() {
					settings.Silent = !sound
				}
			})
		},
		func() {
			settingsRow(c, i18n.Text("settings.notifications.permission"), i18n.Text("settings.notifications.permissionHelp"), func() {
				if macOSPermissionsAvailable {
					if ui.Button(c, i18n.Text("settings.notifications.viewPermission")).Small().Text().Clicked() {
						w.openSettingsSection(permissionsSection)
					}
					return
				}
				if ui.Button(c, i18n.Text("settings.notifications.enablePermission")).Small().Text().Disabled(w.manager == nil || w.manager.requestPermission == nil).Clicked() {
					go w.manager.requestPermission()
				}
			})
		},
	)
	external, deduplicate := !settings.ExternalDisabled, !settings.RepeatHostAlerts
	settingsGroup(c, i18n.Text("settings.notifications.external"),
		func() {
			settingsRow(c, i18n.Text("settings.notifications.externalAgents"), i18n.Text("settings.notifications.externalAgentsHelp"), func() {
				if ui.Switch(c, &external).A11yLabel(i18n.Text("settings.notifications.externalAgents")).Changed() {
					settings.ExternalDisabled = !external
				}
			})
		},
		func() {
			settingsRow(c, i18n.Text("settings.notifications.deduplicate"), i18n.Text("settings.notifications.deduplicateHelp"), func() {
				if ui.Switch(c, &deduplicate).A11yLabel(i18n.Text("settings.notifications.deduplicate")).Disabled(!external).Changed() {
					settings.RepeatHostAlerts = !deduplicate
				}
			})
		},
	)

	var reasons []func()
	for _, reason := range []model.Reason{model.Approval, model.Answer, model.Inferred, model.Failure, model.Done} {
		reasons = append(reasons, func() {
			settingsRow(c, reason.Label(), i18n.Text("settings.notifications.reasonHelp"), func() {
				on := !settings.DisabledReasons[reason]
				if ui.Switch(c, &on).A11yLabel(reason.Label()).Small().Changed() {
					if settings.DisabledReasons == nil {
						settings.DisabledReasons = make(map[model.Reason]bool)
					}
					settings.DisabledReasons[reason] = !on
				}
			})
		})
	}
	for _, session := range w.state.Sessions {
		reasons = append(reasons, func() {
			settingsRow(c, session.Name, i18n.Text("settings.notifications.muteSessionHelp"), func() {
				muted := settings.MutedSessions[session.ID]
				if ui.Switch(c, &muted).A11yLabel(i18n.Text("settings.notifications.muteSession", "session", session.Name)).Small().Changed() {
					if settings.MutedSessions == nil {
						settings.MutedSessions = make(map[string]bool)
					}
					settings.MutedSessions[session.ID] = muted
				}
			})
		})
	}
	settingsGroup(c, i18n.Text("settings.notifications.eventsAndMuting"), reasons...)
	settingsGroup(c, i18n.Text("settings.notifications.thresholds"),
		func() {
			settingsRow(c, i18n.Text("settings.notifications.commandDuration"), i18n.Text("settings.notifications.commandDurationHelp"), func() {
				ui.Row(c, func() {
					durationInput(c, i18n.Text("settings.notifications.commandSuccess"), &settings.CompletionSeconds, 10)
					durationInput(c, i18n.Text("settings.notifications.commandFailure"), &settings.FailureSeconds, 3)
					durationInput(c, i18n.Text("settings.notifications.codexIdle"), &settings.IdleSeconds, 3)
				}, layout.Gap(8))
			})
		},
	)
}

func (w *Window) hookSettings(c *ui.Context) {
	settingsGroup(c, i18n.Text("settings.hooks.title"),
		func() {
			settingsRow(c, i18n.Text("settings.hooks.mode"), i18n.Text("settings.hooks.modeHelp"), func() {
				for _, mode := range []struct {
					key   model.AgentHookMode
					label string
				}{
					{model.AgentHooksPerLaunch, i18n.Text("settings.hooks.perLaunch")}, {model.AgentHooksGlobal, i18n.Text("settings.hooks.global")},
				} {
					if ui.Button(c, mode.label).Small().Disabled(w.agentHookMode == mode.key).Clicked() {
						w.agentHookMode = mode.key
						w.queueSettingsSave()
					}
				}
			})
		},
		func() {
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
		},
		func() {
			settingsRow(c, i18n.Text("settings.hooks.claudeCodex"), i18n.Text("settings.hooks.claudeCodexHelp"), func() {
				if ui.Button(c, i18n.Text("settings.hooks.previewInstall")).Small().Text().Clicked() {
					w.previewHooks(false)
				}
				if ui.Button(c, i18n.Text("settings.hooks.previewRemove")).Small().Text().Clicked() {
					w.previewHooks(true)
				}
			})
		},
		func() {
			settingsRow(c, i18n.Text("settings.hooks.health"), i18n.Text("settings.hooks.healthHelp"), func() {
				if ui.Button(c, i18n.Text("settings.hooks.checkHealth")).Small().Text().Clicked() {
					w.checkHookHealth()
				}
			})
		},
		func() {
			settingsRow(c, i18n.Text("settings.hooks.approvalPatterns"), i18n.Text("settings.hooks.approvalPatternsHelp"), func() {
				patterns := strings.Join(w.notificationSettings.ApprovalPatterns, " | ")
				if ui.Input(c, &patterns).A11yLabel(i18n.Text("settings.hooks.approvalPatternsLabel")).Layout(layout.W(230)).Changed() {
					var items []string
					for part := range strings.SplitSeq(patterns, "|") {
						if part = strings.TrimSpace(part); part != "" {
							items = append(items, part)
						}
					}
					w.notificationSettings.ApprovalPatterns = items
				}
			})
		},
	)
}

func (w *Window) openProjectPage(suffix string) {
	if w.manager != nil {
		w.manager.app.Post(func() {
			if err := shell.OpenURL(w.manager.app, "https://github.com/tangoui/ohtty"+suffix); err != nil {
				w.reportProblem(fmt.Sprint(err))
				w.invalidate()
			}
		})
	}
}

func (w *Window) quickNotificationSettings() model.Settings {
	if w.settingsPending != nil {
		return *w.settingsPending
	}
	if w.settingsSaving {
		return w.settingsLastEdit
	}
	return w.state.Settings
}

func (w *Window) settingsMenu(c *ui.Context) {
	now := time.Now()
	until := w.quickNotificationSettings().Notifications.MutedUntil.Local()
	muted := now.Before(until)
	muteStatus := i18n.Text("settings.menu.notMuted")
	if muted {
		muteStatus = i18n.Text("settings.menu.muteUntil", "time", until.Format("01-02 15:04"))
	}
	light, dark, system := w.appearanceSetting == "light", w.appearanceSetting == "dark", w.appearanceSetting == ""
	disconnected := w.client == nil
	items := []ui.MenuItem{
		{Key: "appearance", Label: i18n.Text("settings.section.appearance"), Icon: lucide.Palette, Children: []ui.MenuItem{
			{Key: "light", Label: i18n.Text("settings.theme.light"), Icon: lucide.Sun, Radio: &light},
			{Key: "dark", Label: i18n.Text("settings.theme.dark"), Icon: lucide.Moon, Radio: &dark},
			{Key: "system", Label: i18n.Text("settings.theme.system"), Icon: lucide.Monitor, Radio: &system},
		}},
		{Key: "notifications", Label: i18n.Text("settings.section.alerts"), Icon: lucide.Bell, Children: []ui.MenuItem{
			{Key: "mute-status", Label: muteStatus, Icon: lucide.Info, Disabled: true},
			{Divider: true},
			{Key: "mute-hour", Label: i18n.Text("settings.menu.muteHour"), Icon: lucide.Clock, Disabled: disconnected},
			{Key: "mute-tomorrow", Label: i18n.Text("settings.menu.muteTomorrow"), Icon: lucide.Moon, Disabled: disconnected},
			{Key: "mute-off", Label: i18n.Text("settings.menu.muteOff"), Icon: lucide.Bell, Disabled: disconnected || !muted},
		}},
		{Key: "hosts", Label: i18n.Text("settings.menu.hosts"), Icon: lucide.Server, Disabled: !w.supportsSSH()},
		{Key: "agent-tools", Label: i18n.Text("settings.menu.agentTools"), Icon: lucide.Terminal},
		{Key: "settings", Label: i18n.Text("settings.menu.settings"), Icon: lucide.Settings, Shortcut: "⌘,"},
		{Divider: true},
		{Key: "help", Label: i18n.Text("settings.menu.help"), Icon: lucide.CircleHelp, Children: []ui.MenuItem{
			{Key: "shortcuts", Label: i18n.Text("settings.menu.shortcuts"), Icon: lucide.Keyboard},
			{Key: "health", Label: i18n.Text("settings.menu.hookHealth"), Icon: lucide.Activity},
			{Divider: true},
			{Key: "updates", Label: i18n.Text("settings.menu.updates"), Icon: lucide.Download},
			{Key: "docs", Label: i18n.Text("settings.menu.docs"), Icon: lucide.BookOpen, Shortcut: "↗"},
			{Key: "github", Label: "GitHub", Icon: lucide.GitBranch, Shortcut: "↗"},
			{Key: "feedback", Label: i18n.Text("settings.menu.feedback"), Icon: lucide.MessageSquare, Shortcut: "↗"},
		}},
		{Divider: true},
		{Key: "quit", Label: i18n.Text("settings.menu.quit"), Icon: lucide.Power, Danger: true, Disabled: disconnected},
	}
	var tip *ui.TooltipW
	dropdown := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Placement(ui.TopStart).MinWidth(180).
		Check("light", &light).Check("dark", &dark).Check("system", &system)
	menu := dismissibleDropdown(c, dropdown, func() {
		tip = ui.Tooltip(c, i18n.Text("settings.menu.button"), func() {
			ui.IconButton(c, lucide.Settings, i18n.Text("settings.menu.button")).Size(28, 16)
		}).Placement("right").Arrow(true)
	})
	tip.Disabled(menu.IsOpen())
	switch choice := menu.Clicked(); choice {
	case "light", "dark":
		w.setAppearance(choice)
	case "system":
		w.setAppearance("")
	case "mute-hour":
		w.setNotificationMute(now.Add(time.Hour))
	case "mute-tomorrow":
		tomorrow := now.AddDate(0, 0, 1)
		w.setNotificationMute(time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 0, 0, 0, 0, now.Location()))
	case "mute-off":
		w.setNotificationMute(time.Time{})
	case "hosts":
		w.openSettingsSection(hostsSection)
	case "agent-tools":
		w.openSettingsSection(agentToolsSection)
	case "settings":
		w.openSettingsSection(generalSection)
	case "shortcuts":
		w.openSettingsSection(shortcutsSection)
	case "health":
		w.openSettingsSection(hooksSection)
		w.checkHookHealth()
	case "updates":
		w.checkAppUpdate()
	case "docs":
		w.openUpdateURL(documentationURL)
	case "github":
		w.openProjectPage("")
	case "feedback":
		w.openProjectPage("/issues/new")
	case "quit":
		w.confirmDaemonQuit = true
	}
}

func (w *Window) setNotificationMute(until time.Time) {
	next := w.quickNotificationSettings()
	next.Notifications.MutedUntil = until
	w.notificationSettings.MutedUntil = until
	w.queueSettingsWrite(next)
	w.flushSettingsSave()
}

func (w *Window) daemonQuitDialog(c *ui.Context) {
	dialog := adaptiveModal(c, &w.confirmDaemonQuit, i18n.Text("settings.menu.quitTitle"), confirmWidth).Danger().OkText(i18n.Text("settings.menu.quit")).CancelText(i18n.Text("settings.cancel"))
	scrollModalBody(c, dialog, true, func() { ui.Text(c, i18n.Text("settings.menu.quitHelp")) })
	if !dialog.Ok() || w.client == nil {
		return
	}
	remote := w.client
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
		defer cancel()
		if err := remote.Call(ctx, ipc.Control{Op: "shutdownAll"}, nil); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			w.post(func() { w.reportProblem(err.Error()) })
		}
	}()
}
