package window

import (
	"context"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

type aiSettingsState struct {
	lastRefresh time.Time
	connections []ipc.AIConnection
	saving      bool
}

func (w *Window) aiControlSettings(c *ui.Context) {
	supported := w.client != nil && w.client.Welcome.Capabilities&ipc.AIControlV1 != 0
	ui.Text(c, settingsSectionTitle(aiControlSection)).Size(c.Theme.FontSizeXL).Weight(text.Semibold)
	ui.Column(c, func() {
		label := i18n.Text("aiControl.enable")
		settingsRow(c, label, i18n.Text("aiControl.enableHelp"), func() {
			enabled := w.state.Settings.AIControl
			if ui.Switch(c, &enabled).A11yLabel(label).Disabled(!supported || w.aiSettings.saving).Changed() {
				w.aiSettings.saving = true
				w.callAISettings(ipc.Control{Op: "aiSetEnabled", AIControl: &enabled}, func(r ipc.Result, err error) {
					w.aiSettings.saving = false
					if err != nil {
						w.settingsError = err.Error()
						return
					}
					w.settingsError = ""
					if r.State != nil {
						w.update(*r.State)
					}
				})
			}
		})
	}, layout.Fill()).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(9).Clip()
	if supported {
		w.refreshAIConnections()
	}
	w.aiPermissionSettings(c, supported)
	w.aiMCPSettings(c)
	w.aiActivitySettings(c)
	connections := w.aiSettings.connections
	if !supported {
		connections = nil
	}
	if len(connections) == 0 {
		ui.Text(c, i18n.Text("aiControl.noClients")).Size(c.Theme.FontSizeSM).Secondary()
		return
	}
	rows := make([]func(), 0, len(connections))
	for _, client := range connections {
		rows = append(rows, func() {
			description := i18n.Text("aiControl.internal")
			if client.External {
				description = i18n.Text("aiControl.external")
			}
			if client.SharedCodex {
				description = i18n.Text("aiControl.sharedCodex")
			}
			settingsRow(c, aiClientName(client.Name), description, func() {
				if client.CanGrant && supported {
					granted := client.Granted
					if ui.Switch(c, &granted).A11yLabel(i18n.Text("aiControl.grantExternal")).Changed() {
						w.sendAIAdmin(ipc.AIAdmin{Client: client.ID, Grant: &granted})
					}
					return
				}
				ui.Text(c, i18n.Text("aiControl.connected")).Size(c.Theme.FontSizeSM).Secondary().Layout(layout.End())
			})
		})
	}
	settingsGroup(c, i18n.Text("aiControl.connected"), rows...)
}

func (w *Window) aiPermissionSettings(c *ui.Context, supported bool) {
	settingsGroup(c, i18n.Text("aiControl.permissions"),
		func() {
			label := i18n.Text("aiControl.confirmSame")
			settingsRow(c, label, "", func() {
				enabled := w.state.Settings.AIConfirmSame
				if ui.Switch(c, &enabled).A11yLabel(label).Disabled(!supported).Changed() {
					w.sendAIAdmin(ipc.AIAdmin{ConfirmSame: &enabled})
				}
			})
		},
		func() {
			label := i18n.Text("aiControl.denyCross")
			settingsRow(c, label, "", func() {
				enabled := w.state.Settings.AIDenyCross
				if ui.Switch(c, &enabled).A11yLabel(label).Disabled(!supported).Changed() {
					w.sendAIAdmin(ipc.AIAdmin{DenyCross: &enabled})
				}
			})
		},
	)
}

func (w *Window) aiActivitySettings(c *ui.Context) {
	var grants []func()
	for _, grant := range w.aiWorkspace.snapshot.Grants {
		grants = append(grants, func() {
			settingsRow(c, aiClientName(grant.Source), grant.Target, func() {
				if ui.Button(c, i18n.Text("aiControl.revoke")).Small().Clicked() {
					w.sendAIAdmin(ipc.AIAdmin{Revoke: grant.ID})
				}
			})
		})
	}
	if len(grants) != 0 {
		settingsGroup(c, i18n.Text("aiControl.grants"), grants...)
	}
	var audit []func()
	for _, entry := range w.aiWorkspace.snapshot.Audit {
		audit = append(audit, func() {
			clock := entry.At.Local().Format("01-02 15:04")
			description := aiClientName(entry.Source) + " · " + clock
			if entry.Target != "" {
				description += " · " + entry.Target
			}
			settingsRow(c, entry.Tool, description, func() {
				label := ui.Text(c, aiOutcomeLabel(entry.Outcome))
				if entry.Outcome == "ok" {
					label.Secondary()
				} else {
					label.Color(c.Theme.Warning.Text)
				}
			})
		})
	}
	if len(audit) != 0 {
		settingsGroup(c, i18n.Text("aiControl.audit"), audit...)
	}
}

func (w *Window) refreshAIConnections() {
	if time.Since(w.aiSettings.lastRefresh) < 2*time.Second || w.ctx == nil {
		return
	}
	w.aiSettings.lastRefresh = time.Now()
	w.callAISettings(ipc.Control{Op: "aiConnections"}, func(r ipc.Result, err error) {
		if err == nil {
			w.aiSettings.connections = r.AIConnections
		}
	})
	time.AfterFunc(2*time.Second, func() {
		if w.ctx.Err() == nil {
			w.post(func() {
				if w.settingsOpen && w.settingsSection == aiControlSection {
					w.invalidate()
				}
			})
		}
	})
}

func (w *Window) callAISettings(request ipc.Control, done func(ipc.Result, error)) {
	go func(remote *client.Client, windowContext context.Context) {
		ctx, cancel := context.WithTimeout(windowContext, 5*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, request, &result)
		w.post(func() {
			if remote == w.client {
				done(result, err)
				return
			}
			w.aiSettings.saving = false
		})
	}(w.client, w.ctx)
}

func aiClientName(name string) string {
	if name == ipc.AIExternalName {
		return i18n.Text("aiControl.externalName")
	}
	return name
}

// aiOutcomeCodes are the result codes an AI call can end with (daemon
// aiError codes, and "ok").
var aiOutcomeCodes = []string{"ok", "busy", "cancelled", "denied", "disabled", "git", "history_unavailable",
	"internal", "invalid_arguments", "invalid_request", "not_found", "operation_failed", "permission_denied",
	"read_only", "target_changed", "terminal_busy", "timeout", "too_large", "unknown_tool"}

// aiOutcomeLabel names an audit entry's result for people.
func aiOutcomeLabel(code string) string {
	if slices.Contains(aiOutcomeCodes, code) {
		return i18n.Text("aiControl.outcome." + code)
	}
	return i18n.Text("aiControl.outcome.unknown", "code", code)
}
