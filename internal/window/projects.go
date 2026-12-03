package window

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/model"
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
	scope := w.tabPickerScope()
	scope.NewSession = scope.Session == ""
	canLaunchAgent := w.agentToolsSupported() && (scope.Host == "local" || w.remoteToolsAvailable())
	if !w.paletteAttention {
		items = []ui.CommandItem{
			{Value: "new", Group: i18n.Text("projects.actions"), Label: i18n.Text("picker.newSession"), Icon: lucide.Plus, Shortcut: "⌘N", Disabled: w.client == nil},
			{Value: "new-agent", Group: i18n.Text("projects.actions"), Label: i18n.Text("projects.newAgent"), Icon: lucide.Plus, Disabled: !canLaunchAgent},
			{Value: "settings", Group: i18n.Text("projects.actions"), Label: i18n.Text("projects.settings"), Icon: lucide.Settings, Shortcut: "⌘,"},
		}
		if w.view.session != "" {
			for _, item := range w.tabCreationItems() {
				if item.Key == "claude" || item.Key == "codex" || item.Key == "custom" {
					continue
				}
				if !item.Divider && len(item.Children) == 0 {
					items = append(items, ui.CommandItem{Value: "tab:" + item.Key, Group: i18n.Text("projects.tabs"), Label: item.Label,
						Icon: item.Icon, Shortcut: item.Shortcut, Disabled: item.Disabled || w.client == nil})
				}
			}
		}
		if canLaunchAgent {
			for _, tool := range agent.Catalog() {
				items = append(items, ui.CommandItem{
					Value: "agent:" + string(tool.ID), Group: i18n.Text("projects.actions"),
					Label: i18n.Text("projects.newNamedAgent", "name", tool.Name), Icon: lucide.Terminal,
					Keywords: []string{string(tool.ID), tool.Name, tool.Program, tool.Alias},
				})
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
		placeholder := i18n.Text("projects.searchSessions")
		if !w.paletteAttention {
			placeholder = i18n.Text("projects.searchCommands")
		}
		command := ui.Command(c, items).Placeholder(placeholder).Empty(empty).
			MaxHeight(panelBodyHeight(c.Size().H, modalChrome(c, false)+tokens.InputHeight)).Layout(layout.Fill())
		if canLaunchAgent && !w.paletteAttention {
			labels := make(map[string]string, len(items))
			for _, item := range items {
				labels[item.Value] = item.Label
			}
			command.Filter(func(value, query string, keywords []string) float64 {
				return paletteCommandScore(value, labels[value], query, keywords)
			})
		}
		item, selected := command.Selected()
		if !selected {
			return
		}
		w.paletteOpen = false
		switch item.Value {
		case "new":
			w.openCreate()
		case "new-agent":
			w.openAgentPicker(scope)
		case "settings":
			w.openSettingsSection(generalSection)
		default:
			if id, ok := strings.CutPrefix(item.Value, "session:"); ok {
				w.showSession(id)
			} else if id, ok := strings.CutPrefix(item.Value, "agent:"); ok {
				launch := func() {
					w.launchAgentChoice(scope, model.AgentLaunchChoice{AgentID: agent.ID(id), Surface: "terminal"})
				}
				if w.activeFileGroup() != nil || !w.confirmWorkspaceLeave(launch) {
					launch()
				}
			} else if choice, ok := strings.CutPrefix(item.Value, "tab:"); ok {
				w.runTabCreation(choice)
			}
		}
	})
}

func paletteCommandScore(value, label, query string, keywords []string) float64 {
	query = strings.ToLower(query)
	if id, isAgent := strings.CutPrefix(value, "agent:"); isAgent {
		if query == "" {
			return 0
		}
		if query == id {
			return 2
		}
		score := float64(0)
		for _, term := range keywords {
			if text := strings.ToLower(term); strings.Contains(text, query) {
				score = max(score, paletteTextScore(text, query))
			}
		}
		return score
	}
	if query == "" {
		return 1
	}
	best := max(paletteTextScore(label, query), paletteTextScore(value, query))
	for _, keyword := range keywords {
		best = max(best, .95*paletteTextScore(keyword, query))
	}
	return best
}

// Keep Tango's matching order for the existing commands and session rows.
func paletteTextScore(label, query string) float64 {
	label = strings.ToLower(label)
	if label == query {
		return 1
	}
	if strings.HasPrefix(label, query) {
		return .9
	}
	if offset := strings.Index(label, query); offset >= 0 {
		previous, _ := utf8.DecodeLastRuneInString(label[:offset])
		if !unicode.IsLetter(previous) && !unicode.IsDigit(previous) {
			return .8
		}
		return .7
	}
	need := []rune(query)
	matched, first := 0, 0
	for offset, letter := range []rune(label) {
		if letter != need[matched] {
			continue
		}
		if matched == 0 {
			first = offset
		}
		matched++
		if matched == len(need) {
			return .1 + .5*float64(len(need))/float64(offset-first+1)
		}
	}
	return 0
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
