package window

import (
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

func (p sidebarPreferences) rowHeight(group string) float32 {
	if p.cardsFor(group) {
		if p.Compact {
			return 34
		}
		return 44
	}
	if p.Compact {
		return 24
	}
	return 30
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
	return []ui.MenuItem{
		{Key: "sidebar-mode", Label: "显示方式", Children: []ui.MenuItem{
			{Key: "sidebar-list", Label: "紧凑列表", Radio: &list},
			{Key: "sidebar-cards", Label: "卡片", Radio: &cards},
		}},
		{Key: "sidebar-density", Label: "会话密度", Children: []ui.MenuItem{
			{Key: "sidebar-standard", Label: "标准", Radio: &standard},
			{Key: "sidebar-compact", Label: "紧凑", Radio: &compact},
		}},
		{Divider: true},
	}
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
	case "sidebar-search":
		w.paletteAttention, w.paletteOpen = false, true
	default:
		return false
	}
	return true
}

func (w *Window) sidebarCreateMenu(c *ui.Context) {
	items := w.sidebarMenuItems()
	if w.sidebarPreferences().Mode == sidebarCards {
		items = append(items, ui.MenuItem{Key: "sidebar-search", Label: "命令面板", Icon: lucide.Search}, ui.MenuItem{Divider: true})
	}
	for _, item := range w.createMenuItems() {
		item.Disabled = w.client == nil || w.busy
		items = append(items, item)
	}
	choice := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Body(func() {
		ui.Tooltip(c, "侧栏更多操作", func() {
			ui.IconButton(c, lucide.Ellipsis, "侧栏更多操作").Size(24, 14)
		})
	}).Clicked()
	if !w.sidebarMenuChoice(choice) {
		w.handleCreateMenu(choice)
	}
}
