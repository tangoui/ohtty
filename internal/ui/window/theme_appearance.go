package window

import (
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui/theme"
	"github.com/tangoui/tango/uihost"
)

type windowAccent struct{ key, color string }

func (a windowAccent) label() string { return i18n.Text(a.key) }

var windowAccents = []windowAccent{
	{"scheme.accent.gray", "#18181b"},
	{"scheme.accent.blue", "#2563eb"},
	{"scheme.accent.orange", "#ea7a1f"},
	{"scheme.accent.green", "#16a34a"},
	{"scheme.accent.purple", "#7c3aed"},
	{"scheme.accent.pink", "#db2777"},
}

func configuredWorkspaceTheme(dark bool, prefs terminalAppearance) *theme.Theme {
	var options []theme.ShadcnArg
	if dark {
		options = append(options, theme.Dark())
	}
	for _, accent := range windowAccents[1:] {
		if prefs.Accent == accent.color {
			options = append(options, theme.WithPrimary(theme.Hex(accent.color)))
			break
		}
	}
	th := theme.Shadcn(options...)
	tuneWindowTheme(th)
	if prefs.WindowFollows {
		background := theme.Hex(prefs.scheme(dark).Background)
		th.BgLayout = theme.Mix(th.BgLayout, background, .65)
	}
	return th
}

func (w *Window) terminalAppearance() terminalAppearance {
	if w.manager != nil {
		return w.manager.sidebar.TerminalAppearance
	}
	return w.appearancePrefs
}

func (w *Window) setTerminalAppearance(prefs terminalAppearance, themeChanged bool) {
	if w.manager == nil {
		w.appearancePrefs = prefs
		w.invalidate()
		return
	}
	w.manager.sidebar.TerminalAppearance = prefs
	for _, window := range w.manager.windows {
		window.paletteSync.client = nil
	}
	w.manager.scheduleSidebarWrite()
	w.manager.refreshAppearance(themeChanged)
}

func (m *Manager) refreshAppearance(themeChanged bool) {
	if m.app == nil {
		return
	}
	m.app.Post(func() {
		for _, window := range m.windows {
			if !themeChanged {
				window.invalidate()
				continue
			}
			followSystem := window.appearanceSetting == ""
			uihost.FollowSystemTheme(window.runner, followSystem)
			if !followSystem {
				window.runner.SetTheme(configuredWorkspaceTheme(window.appearanceSetting == "dark", m.sidebar.TerminalAppearance))
			}
		}
	})
}

func (w *Window) setAppearance(appearance string) {
	w.appearanceSetting = appearance
	w.appearanceView.slot = ""
	if w.manager == nil {
		w.invalidate()
		return
	}
	w.manager.sidebar.Appearance = appearance
	for _, window := range w.manager.windows {
		window.appearanceSetting = appearance
		window.appearanceView.slot = ""
	}
	w.manager.scheduleSidebarWrite()
	w.manager.refreshAppearance(true)
}

func (w *Window) terminalFontSize() int {
	if w.manager != nil && w.manager.sidebar.TerminalFontSize >= 11 && w.manager.sidebar.TerminalFontSize <= 18 {
		return w.manager.sidebar.TerminalFontSize
	}
	return 13
}
