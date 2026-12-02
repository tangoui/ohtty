package window

import (
	"sort"
	"strings"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

func (w *Window) commandPalette(c *ui.Context) {
	if !w.paletteOpen {
		return
	}
	width := chooserWidth.fit(c.Size().W)
	commandTheme := c.ThemeFor(theme.CompCommand)
	style := text.Style{Size: commandTheme.FontSize}
	tokens := commandTheme.Components.Command
	modalPadding := c.ThemeFor(theme.CompModal).Components.Modal.Padding
	labelWidth := width - 2*(modalPadding+tokens.ListPadding+tokens.ItemPaddingInline) - tokens.ItemIconSize - tokens.ItemGap - 8
	var items []ui.CommandItem
	if !w.paletteAttention {
		items = []ui.CommandItem{
			{Value: "new", Group: i18n.Text("projects.actions"), Label: i18n.Text("picker.newSession"), Icon: lucide.Plus, Shortcut: "⌘N", Disabled: w.client == nil},
			{Value: "settings", Group: i18n.Text("projects.actions"), Label: i18n.Text("projects.settings"), Icon: lucide.Settings, Shortcut: "⌘,"},
		}
		if w.view.session != "" {
			for _, item := range w.tabCreationItems() {
				if !item.Divider && len(item.Children) == 0 {
					items = append(items, ui.CommandItem{Value: "tab:" + item.Key, Group: i18n.Text("projects.tabs"), Label: item.Label,
						Icon: item.Icon, Shortcut: item.Shortcut, Disabled: item.Disabled || w.client == nil})
				}
			}
		}
	}
	if !w.paletteAttention && w.supportsSSH() {
		for _, host := range w.state.SSHHosts {
			items = append(items, ui.CommandItem{Value: "tab:ssh-tab:" + host.ID, Group: "SSH", Label: i18n.Text("projects.connectHost", "host", host.Name), Icon: lucide.Server})
			if w.remoteToolsAvailable() {
				items = append(items, ui.CommandItem{Value: "tab:sftp:" + host.ID, Group: "SSH", Label: i18n.Text("projects.openRemoteFiles", "host", host.Name), Icon: lucide.Folder})
			}
		}
	}
	for _, session := range w.state.Sessions {
		status := w.sessionAppearance(session)
		if w.paletteAttention && !status.attention {
			continue
		}
		label := w.sessionTitle(session)
		if w.paletteAttention {
			label += " · " + status.label
		}
		directory := w.sessionDirectory(session)
		location := inspectLabel(homePath(w.home, directory))
		items = append(items, ui.CommandItem{Value: "session:" + session.ID, Group: i18n.Text("projects.sessions"),
			Label:    paletteLocation(label, location, labelWidth, style),
			Keywords: []string{session.Dir, directory, location}, Icon: lucide.Terminal})
	}
	dialogTitle, empty := i18n.Text("projects.commandPalette"), i18n.Text("projects.noMatches")
	if w.paletteAttention {
		dialogTitle, empty = i18n.Text("projects.attentionCenter"), i18n.Text("projects.noSessionsNeedAttention")
	}
	adaptiveModal(c, &w.paletteOpen, dialogTitle, chooserWidth).NoFooter().Closable(false).Body(func() {
		item, selected := ui.Command(c, items).Placeholder(i18n.Text("projects.searchSessions")).Empty(empty).
			MaxHeight(panelBodyHeight(c.Size().H, modalChrome(c, false)+tokens.InputHeight)).Layout(layout.Fill()).Selected()
		if !selected {
			return
		}
		w.paletteOpen = false
		switch item.Value {
		case "new":
			w.openCreate()
		case "settings":
			w.openSettingsSection(generalSection)
		default:
			if id, ok := strings.CutPrefix(item.Value, "session:"); ok {
				w.showSession(id)
			} else if choice, ok := strings.CutPrefix(item.Value, "tab:"); ok {
				w.runTabCreation(choice)
			}
		}
	})
}

// Keep the end of a long path, where the project or directory name is.
func paletteLocation(label, location string, width float32, style text.Style) string {
	if location == "" || location == label {
		return label
	}
	prefix := label + "  ·  "
	if text.Width(prefix+location, style) <= width {
		return prefix + location
	}
	path := []rune(location)
	start := sort.Search(len(path), func(i int) bool {
		return text.Width(prefix+"…"+string(path[i:]), style) <= width
	})
	if start == len(path) {
		return label
	}
	return prefix + "…" + string(path[start:])
}
