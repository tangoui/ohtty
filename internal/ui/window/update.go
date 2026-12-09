package window

import (
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/update"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

const documentationURL = "https://tangoui.github.io/ohtty/"

func (m *Manager) SetVersion(version string)             { m.version = version }
func (m *Manager) SetUpdater(updater *update.Controller) { m.updater = updater }
func (m *Manager) OnConnected(fn func())                 { m.connected = fn }

func (m *Manager) UpdateChanged() {
	m.app.Post(func() {
		for _, window := range m.windows {
			window.invalidate()
		}
	})
}

func (m *Manager) QuitForUpdate() {
	m.app.Post(func() {
		for _, window := range m.windows {
			window.flushSettingsSave()
		}
		m.flushSidebar()
		m.app.Quit()
	})
}

func (w *Window) appVersion() string {
	if w.manager == nil || w.manager.version == "" {
		return "dev"
	}
	return w.manager.version
}

func (w *Window) updateController() *update.Controller {
	if w.manager == nil {
		return nil
	}
	return w.manager.updater
}

func (w *Window) checkAppUpdate() {
	w.updateOpen = true
	if controller := w.updateController(); controller != nil {
		controller.Check()
	}
}

func (w *Window) updateHint(c *ui.Context, compact bool) {
	controller := w.updateController()
	if controller == nil {
		return
	}
	state := controller.Snapshot()
	if state.Version == "" || state.Skipped || state.Mode == update.Off {
		return
	}
	label := i18n.Text("update.newVersion", "version", state.Version)
	if compact {
		sidebarTitleButton(c, 24, lucide.Download, label, label, false, func() { w.updateOpen = true })
		return
	}
	if ui.Button(c, label).Icon(lucide.Download).Small().Text().Layout(layout.MinW(0)).Clicked() {
		w.updateOpen = true
	}
}

func (w *Window) updateSettings(c *ui.Context) {
	controller := w.updateController()
	var state update.Snapshot
	if controller != nil {
		state = controller.Snapshot()
	}
	options := []ui.MenuItem{
		{Key: string(update.Auto), Label: i18n.Text("update.autoMode")},
		{Key: string(update.Notify), Label: i18n.Text("update.notifyMode")},
		{Key: string(update.Off), Label: i18n.Text("update.offMode")},
	}
	settingsGroup(c, i18n.Text("update.section"),
		func() {
			settingsRow(c, i18n.Text("update.automatic"), i18n.Text("update.checkInterval"), func() {
				if controller == nil {
					ui.Text(c, i18n.Text("update.unsupported")).Secondary()
					return
				}
				menu := dismissibleDropdown(c, ui.Dropdown(c, options).Trigger(ui.TriggerClick), func() {
					for _, option := range options {
						if option.Key == string(state.Mode) {
							ui.Button(c, option.Label).Small().A11yLabel(i18n.Text("update.automatic"))
						}
					}
				})
				if selected := menu.Clicked(); selected != "" {
					controller.SetMode(update.Mode(selected))
				}
			})
		},
		func() {
			settingsRow(c, i18n.Text("update.check"), updateStatus(state), func() {
				if ui.Button(c, i18n.Text("update.checkNow")).Small().
					Disabled(controller == nil || state.Mode == update.Off || state.Phase != "").Clicked() {
					w.checkAppUpdate()
				}
			})
		},
		func() {
			settingsRow(c, i18n.Text("permissions.title"), i18n.Text("update.permissionsDetail"), func() {
				if ui.Button(c, i18n.Text("update.permissionsGuide")).Small().Text().Clicked() {
					w.openUpdateURL(documentationURL + i18n.Text("update.permissionsGuidePath"))
				}
			})
		},
	)
}

func (w *Window) updateDialog(c *ui.Context) {
	if !w.updateOpen {
		return
	}
	controller := w.updateController()
	var state update.Snapshot
	if controller != nil {
		state = controller.Snapshot()
	}
	title := i18n.Text("update.check")
	if state.Version != "" {
		title = i18n.Text("update.newVersion", "version", state.Version)
	}
	available := controller != nil && state.Mode != update.Off && state.Version != "" && !state.Skipped
	dialog := adaptiveModal(c, &w.updateOpen, title, detailWidth).Footer(func() {
		if available && ui.Button(c, i18n.Text("update.skip")).Text().Disabled(state.Phase == "installing").Clicked() {
			controller.Skip()
			w.updateOpen = false
		}
		ui.Row(c, func() {}, layout.Grow(1))
		closeLabel := i18n.Text("update.close")
		if available {
			closeLabel = i18n.Text("update.later")
		}
		if ui.Button(c, closeLabel).Clicked() {
			if available {
				controller.Later()
			}
			w.updateOpen = false
		}
		if available && ui.Button(c, i18n.Text("update.install")).Primary().Disabled(state.Phase != "").Clicked() {
			controller.Install()
		}
	})
	scrollModalBody(c, dialog, true, func() {
		ui.Column(c, func() {
			if controller == nil {
				ui.Text(c, i18n.Text("update.unsupportedDetail"))
				return
			}
			if status := updateStatus(state); status != "" {
				ui.Text(c, status)
			}
			if state.Notes != "" {
				notes := ui.Markdown(c, strings.TrimSpace(state.Notes)).ReadOnlyTasks(true)
				if url := notes.ClickedLink(); strings.HasPrefix(url, "https://") {
					w.openUpdateURL(url)
				}
			}
		}, layout.Gap(8), layout.Fill())
	})
}

func updateStatus(state update.Snapshot) string {
	switch {
	case state.Mode == update.Off:
		return i18n.Text("update.disabled")
	case state.Phase == "checking":
		return i18n.Text("update.checking")
	case state.Phase == "downloading":
		return i18n.Text("update.downloading")
	case state.Phase == "installing":
		return i18n.Text("update.installing")
	case state.Error != "":
		return state.Error
	case state.Skipped:
		return i18n.Text("update.skipped", "version", state.Version)
	case state.Version != "":
		return i18n.Text("update.available", "version", state.Version)
	case state.Checked:
		return i18n.Text("update.upToDate")
	}
	return ""
}

func (w *Window) openUpdateURL(url string) {
	if w.manager != nil {
		w.manager.app.Post(func() {
			if err := shell.OpenURL(w.manager.app, url); err != nil {
				w.reportProblem(err.Error())
			}
		})
	}
}
