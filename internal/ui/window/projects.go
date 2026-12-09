package window

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
)

func (w *Window) commandPalette(c *ui.Context) {
	if !w.paletteOpen {
		w.commandPaletteState = paletteState{}
		return
	}
	var items []ui.CommandItem
	locations := make(map[string]string)
	scope := w.tabPickerScope()
	scope.NewSession = scope.Session == ""
	canLaunchAgent := w.agentToolsSupported() && (scope.Host == "local" || w.remoteToolsAvailable())
	if !w.paletteAttention {
		items = []ui.CommandItem{
			{Value: "new", Group: i18n.Text("projects.actions"), Label: i18n.Text("picker.newSession"), Icon: lucide.Plus, Shortcut: paletteShortcut("N"), Disabled: w.client == nil},
			{Value: "new-agent", Group: i18n.Text("projects.actions"), Label: i18n.Text("projects.newAgent"), Icon: lucide.Plus, Disabled: !canLaunchAgent},
			{Value: "settings", Group: i18n.Text("projects.actions"), Label: i18n.Text("projects.settings"), Icon: lucide.Settings, Shortcut: paletteShortcut(",")},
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
			items = append(items, ui.CommandItem{Value: "tab:ssh-tab:" + host.ID, Group: i18n.Text("projects.ssh"), Label: i18n.Text("projects.connectHost", "host", host.Name), Icon: lucide.Server})
			if w.remoteToolsAvailable() {
				items = append(items, ui.CommandItem{Value: "tab:sftp:" + host.ID, Group: i18n.Text("projects.ssh"), Label: i18n.Text("projects.openRemoteFiles", "host", host.Name), Icon: lucide.Folder})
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
		value := "session:" + session.ID
		if location != label {
			locations[value] = location
		}
		items = append(items, ui.CommandItem{Value: value, Group: i18n.Text("projects.sessions"), Label: label,
			Keywords: []string{session.Dir, directory, location}, Icon: lucide.Terminal})
	}
	title, empty := i18n.Text("projects.commandPalette"), i18n.Text("projects.noMatches")
	placeholder, shortcut := i18n.Text("projects.searchCommands"), paletteShortcut("K")
	if w.paletteAttention {
		title, empty = i18n.Text("projects.attentionCenter"), i18n.Text("projects.noSessionsNeedAttention")
		placeholder, shortcut = i18n.Text("projects.searchSessions"), ""
	}
	showPalette(c, &w.paletteOpen, &w.commandPaletteState, paletteOptions{
		title: title, placeholder: placeholder, shortcut: shortcut, resultRole: a11y.RoleOption,
		results: func(query string, _ bool) paletteResults {
			return paletteResults{rows: commandPaletteRows(items, locations, query), status: empty}
		},
		choose: func(value string, _ bool) {
			switch value {
			case "new":
				w.openCreate()
			case "new-agent":
				w.openAgentPicker(scope)
			case "settings":
				w.openSettingsSection(generalSection)
			default:
				if id, ok := strings.CutPrefix(value, "session:"); ok {
					w.showSession(id)
				} else if id, ok := strings.CutPrefix(value, "agent:"); ok {
					launch := func() {
						w.launchAgentChoice(scope, model.AgentLaunchChoice{AgentID: agent.ID(id), Surface: "terminal"})
					}
					if w.activeFileGroup() != nil || !w.confirmWorkspaceLeave(launch) {
						launch()
					}
				} else if choice, ok := strings.CutPrefix(value, "tab:"); ok {
					w.runTabCreation(choice)
				}
			}
		},
	})
}

func commandPaletteRows(items []ui.CommandItem, locations map[string]string, query string) []paletteRow {
	type rankedRow struct {
		item  ui.CommandItem
		score float64
	}
	type group struct {
		rows []rankedRow
		best float64
	}
	var groups []*group
	byName := make(map[string]*group)
	query = strings.TrimSpace(query)
	for _, item := range items {
		score := paletteCommandScore(item.Value, item.Label, query, item.Keywords)
		if score == 0 {
			continue
		}
		g := byName[item.Group]
		if g == nil {
			g = &group{}
			byName[item.Group] = g
			groups = append(groups, g)
		}
		g.rows = append(g.rows, rankedRow{item, score})
		g.best = max(g.best, score)
	}
	slices.SortStableFunc(groups, func(a, b *group) int { return cmp.Compare(b.best, a.best) })
	var rows []paletteRow
	for _, g := range groups {
		slices.SortStableFunc(g.rows, func(a, b rankedRow) int { return cmp.Compare(b.score, a.score) })
		for _, entry := range g.rows {
			item := entry.item
			description := locations[item.Value]
			accessible := item.Label
			if description != "" && description != item.Label {
				accessible += "  ·  " + description
			}
			rows = append(rows, paletteRow{value: item.Value, label: item.Label, description: description,
				accessible: accessible, group: item.Group, icon: item.Icon, disabled: item.Disabled, shortcut: item.Shortcut})
		}
	}
	return rows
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
