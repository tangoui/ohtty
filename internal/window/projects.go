package window

import (
	"strings"

	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) commandPalette(c *ui.Context) {
	if !w.paletteOpen {
		return
	}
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
		items = append(items, ui.CommandItem{Value: "session:" + session.ID, Group: "会话",
			Label: label, Keywords: []string{session.Dir, w.sessionDirectory(session)}, Icon: lucide.Terminal})
	}
	dialogTitle, empty := "命令面板", "没有匹配的会话或操作"
	if w.paletteAttention {
		dialogTitle, empty = "提醒中心", "没有待处理会话"
	}
	ui.Modal(c, &w.paletteOpen, dialogTitle).Width(520).NoFooter().Closable(false).Body(func() {
		item, selected := ui.Command(c, items).Placeholder("搜索会话").Empty(empty).
			MaxHeight(400).Layout(layout.Fill()).Selected()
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
