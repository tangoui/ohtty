package window

import (
	"sort"
	"strings"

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
			{Value: "new", Group: "操作", Label: "新建会话", Icon: lucide.Plus, Shortcut: "⌘N", Disabled: w.client == nil},
			{Value: "settings", Group: "操作", Label: "设置", Icon: lucide.Settings, Shortcut: "⌘,"},
		}
		if w.view.session != "" {
			for _, item := range w.tabCreationItems() {
				if !item.Divider && len(item.Children) == 0 {
					items = append(items, ui.CommandItem{Value: "tab:" + item.Key, Group: "标签页", Label: item.Label,
						Icon: item.Icon, Shortcut: item.Shortcut, Disabled: item.Disabled || w.client == nil})
				}
			}
		}
	}
	if !w.paletteAttention && w.supportsSSH() {
		for _, host := range w.state.SSHHosts {
			items = append(items, ui.CommandItem{Value: "tab:ssh-tab:" + host.ID, Group: "SSH", Label: "连接 " + host.Name, Icon: lucide.Server})
			if w.remoteToolsAvailable() {
				items = append(items, ui.CommandItem{Value: "tab:sftp:" + host.ID, Group: "SSH", Label: "打开 " + host.Name + " 的远程文件", Icon: lucide.Folder})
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
		items = append(items, ui.CommandItem{Value: "session:" + session.ID, Group: "会话",
			Label:    paletteLocation(label, location, labelWidth, style),
			Keywords: []string{session.Dir, directory, location}, Icon: lucide.Terminal})
	}
	dialogTitle, empty := "命令面板", "没有匹配的会话或操作"
	if w.paletteAttention {
		dialogTitle, empty = "提醒中心", "没有待处理会话"
	}
	adaptiveModal(c, &w.paletteOpen, dialogTitle, chooserWidth).NoFooter().Closable(false).Body(func() {
		item, selected := ui.Command(c, items).Placeholder("搜索会话").Empty(empty).
			MaxHeight(panelBodyHeight(c.Size().H, modalChrome(c, false)+tokens.InputHeight)).Layout(layout.Fill()).Selected()
		if !selected {
			return
		}
		w.paletteOpen = false
		switch item.Value {
		case "new":
			w.openCreate()
		case "settings":
			w.openSettingsSection("通用")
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
