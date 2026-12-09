package window

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
)

type languagePreference struct {
	saved, selected i18n.Language
	revision        uint64
	saving          bool
}

func (m *Manager) observeLanguage(state model.State) {
	language := &m.language
	if state.Revision < language.revision {
		return
	}
	language.revision = state.Revision
	language.saved = i18n.Preference(state.Settings.Language)
	if !language.saving {
		language.selected = language.saved
		m.refreshLanguage()
	}
}

func (m *Manager) refreshLanguage() {
	before := i18n.Current()
	i18n.SetCurrent(m.language.selected)
	if before != i18n.Current() {
		for _, w := range m.windows {
			w.sessionTitles = nil
			w.invalidate()
		}
	}
}

func (m *Manager) saveLanguage(remote *client.Client) {
	language := &m.language
	if language.saving || language.selected == language.saved {
		return
	}
	language.saving = true
	selected := language.selected
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, ipc.Control{Op: "setLanguage", Settings: model.Settings{Language: selected}}, &result)
		m.app.Post(func() {
			if result.State != nil {
				m.observeLanguage(*result.State)
			}
			language.saving = false
			if err != nil {
				language.selected = language.saved
				m.refreshLanguage()
				if m.active != nil {
					m.active.reportProblem(i18n.Text("settings.languageSaveFailed", "error", err))
				}
				return
			}
			if language.selected == selected {
				language.selected = language.saved
				m.refreshLanguage()
			}
			if m.active != nil && m.active.client != nil {
				m.saveLanguage(m.active.client)
			}
		})
	}()
}

func (w *Window) languageSettings(c *ui.Context) {
	if w.manager == nil {
		return
	}
	title := i18n.Text("settings.language")
	settingsGroup(c, "", func() {
		settingsRow(c, title, "", func() {
			const system = "system"
			items := []ui.MenuItem{
				{Key: system, Label: i18n.Text("settings.languageSystem")},
				{Key: string(i18n.Chinese), Label: i18n.Text("settings.languageChinese")},
				{Key: string(i18n.English), Label: i18n.Text("settings.languageEnglish")},
			}
			current := string(w.manager.language.selected)
			if current == "" {
				current = system
			}
			menu := dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick), func() {
				for _, item := range items {
					if current == item.Key {
						ui.Button(c, item.Label).Small().Disabled(w.client == nil).A11yLabel(title)
						break
					}
				}
			})
			if selected := menu.Clicked(); selected != "" && w.client != nil {
				w.manager.language.selected = i18n.Preference(i18n.Language(selected))
				w.manager.refreshLanguage()
				w.manager.saveLanguage(w.client)
			}
		})
	})
}
