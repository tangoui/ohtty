package window

import (
	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
)

type sidebarMode string

const (
	sidebarList  sidebarMode = "list"
	sidebarCards sidebarMode = "cards"
)

type sidebarPreferences struct {
	Mode           sidebarMode `json:"mode,omitempty"`
	Compact        bool        `json:"compact,omitempty"`
	PlainAttention bool        `json:"plainAttention,omitempty"`
}

func (p sidebarPreferences) cardsFor(group string) bool {
	return p.Mode == sidebarCards || group == "attention" && !p.PlainAttention
}

func (w *Window) sidebarPreferences() sidebarPreferences {
	prefs := w.sidebarPrefs
	if w.manager != nil {
		prefs = w.manager.sidebar.SidebarPresentation
	}
	if prefs.Mode != sidebarCards {
		prefs.Mode = sidebarList
	}
	return prefs
}

func (w *Window) updateSidebarPreferences(prefs sidebarPreferences) {
	if prefs == w.sidebarPreferences() {
		return
	}
	if w.manager == nil {
		w.sidebarPrefs = prefs
		w.invalidate()
		return
	}
	w.manager.sidebar.SidebarPresentation = prefs
	w.manager.scheduleSidebarWrite()
	for _, window := range w.manager.windows {
		window.invalidate()
	}
}

func (w *Window) setSidebarMode(mode sidebarMode) {
	prefs := w.sidebarPreferences()
	prefs.Mode = mode
	w.updateSidebarPreferences(prefs)
}

func (w *Window) setSidebarDensity(compact bool) {
	prefs := w.sidebarPreferences()
	prefs.Compact = compact
	w.updateSidebarPreferences(prefs)
}

func (w *Window) setSidebarAttentionCards(cards bool) {
	prefs := w.sidebarPreferences()
	prefs.PlainAttention = !cards
	w.updateSidebarPreferences(prefs)
}

func (w *Window) sidebarMenuItems() []ui.MenuItem {
	prefs := w.sidebarPreferences()
	list, cards := prefs.Mode == sidebarList, prefs.Mode == sidebarCards
	standard, compact := !prefs.Compact, prefs.Compact
	items := []ui.MenuItem{
		{Key: "sidebar-mode", Label: i18n.Text("sidebar.viewMode"), Children: []ui.MenuItem{
			{Key: "sidebar-list", Label: i18n.Text("sidebar.compactList"), Radio: &list},
			{Key: "sidebar-cards", Label: i18n.Text("sidebar.cards"), Radio: &cards},
		}},
		{Key: "sidebar-density", Label: i18n.Text("sidebar.sessionDensity"), Children: []ui.MenuItem{
			{Key: "sidebar-standard", Label: i18n.Text("sidebar.standard"), Radio: &standard},
			{Key: "sidebar-compact", Label: i18n.Text("sidebar.compact"), Radio: &compact},
		}},
		{Divider: true},
	}
	return append(items, w.createMenuItems()...)
}

func (w *Window) sidebarMenuChoice(key string) bool {
	switch key {
	case "sidebar-list":
		w.setSidebarMode(sidebarList)
	case "sidebar-cards":
		w.setSidebarMode(sidebarCards)
	case "sidebar-standard":
		w.setSidebarDensity(false)
	case "sidebar-compact":
		w.setSidebarDensity(true)
	default:
		return false
	}
	return true
}

func (w *Window) sidebarCreateMenu(c *ui.Context, size float32) {
	var tip *ui.TooltipW
	menu := dismissibleDropdown(c, ui.Dropdown(c, w.sidebarMenuItems()).Trigger(ui.TriggerClick), func() {
		tip = ui.Tooltip(c, i18n.Text("sidebar.moreSidebarActions"), func() {
			ui.IconButton(c, lucide.Ellipsis, i18n.Text("sidebar.moreSidebarActions")).Size(size, 14)
		})
	})
	tip.Disabled(menu.IsOpen())
	choice := menu.Clicked()
	if !w.sidebarMenuChoice(choice) {
		w.handleCreateMenu(choice)
	}
}
