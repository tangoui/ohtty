package window

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

const (
	pickerRowHeight      = 36
	pickerInstallHeight  = 102
	pickerInstalledGroup = "picker.group.installed"
	pickerOtherGroup     = "picker.group.other"
)

type agentPickerRow struct {
	key, group, label, detail string
	item                      agent.Inventory
	icon                      *icon.Icon
	missing, recent           bool
	sshHost                   string
}

func (p *agentPicker) rows(shellName string, hosts []model.SSHHost, ssh, remoteTools bool) []agentPickerRow {
	query := strings.ToLower(strings.TrimSpace(p.query))
	if p.chooseSSHHost {
		rows := pickerSSHHostRows(hosts, query, remoteTools)
		return append(rows, agentPickerRow{key: "ssh-back", label: i18n.Text("picker.backToNewTab"), icon: lucide.ArrowLeft})
	}
	other := []agentPickerRow{
		{key: "files", group: pickerOtherGroup, label: i18n.Text("picker.files"), detail: i18n.Text("picker.openCurrentFolder"), icon: lucide.Folder},
		{key: "git", group: pickerOtherGroup, label: "Git", detail: i18n.Text("picker.openCurrentRepo"), icon: lucide.GitBranch},
		{key: "custom", group: pickerOtherGroup, label: i18n.Text("picker.customCommand"), detail: i18n.Text("picker.runInCurrentFolder"), icon: lucide.Terminal},
	}
	if p.scope.Host != "local" {
		other = other[2:]
		if remoteTools {
			other = append([]agentPickerRow{
				{key: "remote-files", group: pickerOtherGroup, label: i18n.Text("picker.remoteFiles"), detail: i18n.Text("picker.browseSSHFolder"), icon: lucide.Folder},
				{key: "remote-git", group: pickerOtherGroup, label: i18n.Text("picker.remoteGit"), detail: i18n.Text("picker.openSSHRepo"), icon: lucide.GitBranch},
			}, other...)
		}
	}
	if ssh {
		label, detail := i18n.Text("picker.sshHosts"), i18n.Text("picker.connectSavedHost")
		if remoteTools && slices.ContainsFunc(hosts, func(host model.SSHHost) bool { return !host.HasSSH() && host.TransferConfig().Enabled }) {
			label, detail = i18n.Text("picker.sshFTPHosts"), i18n.Text("picker.connectHostOrBrowse")
		}
		other = append(other, agentPickerRow{key: "ssh-hosts", group: pickerOtherGroup, label: label, detail: detail, icon: lucide.Server})
	}
	shellRow := agentPickerRow{key: "shell", group: "picker.group.shell", label: shellName, detail: i18n.Text("picker.defaultShell"), icon: lucide.Terminal}
	toRow := func(item agent.Inventory) agentPickerRow {
		return agentPickerRow{key: string(item.Tool.ID), label: item.Tool.Name,
			detail: item.Selected().Version, item: item, missing: item.Selected().Path == ""}
	}
	if query != "" {
		var rows []agentPickerRow
		if strings.Contains("shell "+strings.ToLower(shellName), query) {
			rows = append(rows, shellRow)
		}
		for _, item := range pickerMatches(p.items, query) {
			rows = append(rows, toRow(item))
		}
		if !p.scope.NewSession {
			if ssh {
				rows = append(rows, pickerSSHHostRows(hosts, query, remoteTools)...)
			}
			for _, row := range other {
				if strings.Contains(strings.ToLower(row.label+" "+row.detail), query) {
					rows = append(rows, row)
				}
			}
		}
		rank := func(row agentPickerRow) int {
			name := strings.ToLower(row.label)
			switch {
			case name == query || row.key == query || row.sshHost != "" && strings.TrimPrefix(name, "ssh · ") == query:
				return 0
			case row.missing:
				return 3
			case strings.HasPrefix(name, query):
				return 1
			default:
				return 2
			}
		}
		slices.SortStableFunc(rows, func(a, b agentPickerRow) int { return rank(a) - rank(b) })
		for i := range rows {
			rows[i].group = ""
		}
		return rows
	}

	var recent, installed, missing []agentPickerRow
	for _, item := range p.items {
		row := toRow(item)
		switch {
		case row.missing:
			row.group = "picker.group.uninstalled"
			missing = append(missing, row)
		case item.Tool.ID == p.recent.AgentID:
			row.group, row.recent = "picker.group.recent", true
			recent = append(recent, row)
		default:
			row.group = pickerInstalledGroup
			installed = append(installed, row)
		}
	}
	rows := append(recent, shellRow)
	rows = append(rows, installed...)
	if len(missing) > 0 {
		if p.showMissing {
			rows = append(rows, missing...)
		} else {
			rows = append(rows, agentPickerRow{key: "uninstalled", label: i18n.Count("picker.uninstalledCount", len(missing)), icon: lucide.Plus})
		}
	}
	if !p.scope.NewSession {
		rows = append(rows, other...)
	}
	return rows
}

func (p *agentPicker) selectRow(row agentPickerRow) {
	if p.selected == row.key && p.choice.AgentID == agent.ID(row.key) {
		return
	}
	p.selected = row.key
	if p.recent.AgentID == agent.ID(row.key) {
		p.choice = p.recent
	} else {
		p.choice = model.AgentLaunchChoice{AgentID: agent.ID(row.key), Surface: "terminal"}
	}
	p.trusted = false
}

func (w *Window) renderAgentPicker(c *ui.Context) {
	p := &w.agentPicker
	if !p.open {
		return
	}
	title := i18n.Text("picker.newTab")
	if p.scope.NewSession {
		title = i18n.Text("picker.newSession")
	}
	if p.chooseSSHHost {
		title = i18n.Text("picker.chooseSSHHost")
	}
	localTheme := *c.Theme
	localTheme.Components.Modal.Padding = 0
	localTheme.Components.Modal.PaddingBlock = 0
	localTheme.Components.Modal.HeaderMarginBottom = 0
	localTheme.Components.Modal.Radius = 12
	localTheme.Components.Modal.BorderColor = c.Theme.BorderSecondary
	localTheme.ItemSelectedBg = theme.Hex("#e8edf6")
	if localTheme.Dark {
		localTheme.ItemSelectedBg = theme.Hex("#2b3445")
	}
	base := c.Theme
	c.Theme = &localTheme
	defer func() { c.Theme = base }()
	top := max(panelMargin, min(70, c.Size().H*0.13))
	adaptiveModal(c, &p.open, title, chooserWidth).Top(top).NoFooter().Closable(false).Header(func() {}).Body(func() {
		ui.Column(c, func() { w.agentPickerBody(c, p) }).Radius(12).Clip()
	})
}

func (w *Window) agentPickerBody(c *ui.Context, p *agentPicker) {
	var field *ui.InputW
	ui.Row(c, func() {
		label, placeholder := i18n.Text("picker.searchTools"), i18n.Text("picker.searchToolsPlaceholder")
		if p.chooseSSHHost {
			label, placeholder = i18n.Text("picker.searchSSHHosts"), i18n.Text("picker.searchSavedHosts")
		}
		field = ui.Input(c, &p.query).A11yLabel(label).Placeholder(placeholder).
			Prefix(lucide.Search).Borderless().Layout(layout.H(40), layout.Grow(1), layout.MinW(0))
		if p.focus {
			field.Focus()
			p.focus = false
		}
		if !p.chooseSSHHost {
			w.pickerLocation(c, p)
		}
	}, layout.H(46), layout.Middle(), layout.Gap(6), layout.PadVH(0, 12))
	p.searchFocused = field.Focused()
	pickerDivider(c)
	if p.scope.NewSession {
		ui.Row(c, func() {
			ui.Icon(c, lucide.Folder).Size(14).Color(c.Theme.TextSecondary)
			ui.Input(c, &p.scope.Directory).A11yLabel(i18n.Text("picker.workingDirectory")).Borderless().Layout(layout.H(32), layout.Grow(1), layout.MinW(0))
		}, layout.H(34), layout.Middle(), layout.PadVH(0, 14), layout.Gap(7))
		pickerDivider(c)
	}
	shellName := filepath.Base(os.Getenv("SHELL"))
	if shellName == "." || shellName == "" {
		shellName = "Shell"
	}
	if p.scope.Host != "local" {
		shellName = "Shell"
	}
	rows := p.rows(shellName, w.state.SSHHosts, w.supportsSSH(), w.remoteToolsAvailable())
	changed := field.Changed()
	index := slices.IndexFunc(rows, func(row agentPickerRow) bool { return row.key == p.selected })
	waitingInventory := p.loading && !p.chooseSSHHost
	// Preserve the remembered agent until the asynchronous inventory can confirm it.
	if waitingInventory && p.query == "" && index < 0 && len(rows) > 0 {
		index = 0
	} else if len(rows) > 0 && (changed || index < 0) {
		index = 0
		p.selectRow(rows[index])
	}
	move, open, alternate := p.move, p.submit || field.Submitted(), p.alternate
	p.move, p.submit, p.alternate = 0, false, false
	if move != 0 && len(rows) > 0 {
		index = min(max(index+move, 0), len(rows)-1)
		p.selectRow(rows[index])
		c.Invalidate()
	}
	var selected agentPickerRow
	if index >= 0 && index < len(rows) {
		selected = rows[index]
	}
	chat := p.scope.Host == "local" && w.chatPickerCapable(agent.ID(selected.key)) && !selected.missing
	if !chat && p.selected == selected.key {
		p.choice.Surface = "terminal"
	}
	if open && index >= 0 && !w.busy && !(waitingInventory && p.query == "" && p.selected != selected.key) {
		p.selectRow(selected)
		w.activatePickerRow(p, selected, alternate && chat)
		if !p.open {
			return
		}
	}

	height := float32(12 + len(rows)*pickerRowHeight)
	lastGroup := ""
	for _, row := range rows {
		if row.group != "" && row.group != lastGroup {
			height += 22
		}
		lastGroup = row.group
	}
	if selected.missing {
		height += pickerInstallHeight
	}
	if p.problem != "" || len(rows) == 0 && !p.loading && p.inventoryError == "" {
		height += 30
	}
	cold := !p.chooseSSHHost && p.loading && len(p.items) == 0
	inventoryFailed := !p.chooseSSHHost && p.inventoryError != ""
	inventoryAt := slices.IndexFunc(rows, func(row agentPickerRow) bool { return row.group == pickerInstalledGroup })
	if (cold || inventoryFailed) && inventoryAt < 0 {
		if p.query == "" {
			inventoryAt = min(1, len(rows))
		} else {
			inventoryAt = 0
		}
		height += 22
	}
	if cold {
		height += 3 * pickerRowHeight
	}
	if inventoryFailed {
		height += pickerRowHeight
	}
	extra := float32(0)
	if chat && p.choice.Surface == "chat" && agent.ChatNeedsTrust(p.choice.AgentID) {
		extra = 34
	}
	if p.scope.NewSession {
		extra += 35
	}
	height = min(height, panelBodyHeight(c.Size().H, 87+extra))
	var listY, revealY float64
	installedCount := 0
	for _, row := range rows {
		if row.group == pickerInstalledGroup {
			installedCount++
		}
	}
	rowsBox := ui.Scroll(c, func() {
		ui.Column(c, func() {
			if p.problem != "" {
				ui.Row(c, func() {
					problem := chatProblemText(p.problem)
					ui.Tooltip(c, problem, func() {
						ui.Text(c, problem).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
					})
					if ui.Button(c, i18n.Text("picker.checkAgain")).Small().Text().Clicked() {
						w.requestAgentPickerInventory(true)
					}
				}, layout.H(30), layout.Middle(), layout.Gap(6), layout.PadVH(0, 10))
				listY += 30
			}
			group := ""
			for i, row := range rows {
				if i == inventoryAt {
					listY += w.drawPickerInventoryStatus(c, p, installedCount, cold)
					if row.group == pickerInstalledGroup {
						group = row.group
					}
				}
				if row.group != "" && row.group != group {
					ui.Row(c, func() {
						ui.Text(c, i18n.Text(row.group)).Size(11.5).Weight(text.Semibold).Secondary()
					}, layout.H(22), layout.Middle(), layout.Gap(6), layout.PadVH(0, 10))
					listY += 22
				}
				group = row.group
				if i == index {
					revealY = listY
				}
				ui.Key(c, "picker-row-"+row.key, func() {
					clicked := false
					ui.Column(c, func() {
						clicked = w.drawPickerRow(c, row, i == index, p.choice.Surface, p.query)
					})
					if clicked && !w.busy {
						p.selectRow(row)
						if !row.missing {
							w.activatePickerRow(p, row, false)
						} else {
							c.Invalidate()
						}
					}
					if i == index && row.missing {
						w.drawPickerInstall(c, p, row)
					}
				})
				listY += pickerRowHeight
				if i == index && row.missing {
					listY += pickerInstallHeight
				}
			}
			if inventoryAt == len(rows) {
				w.drawPickerInventoryStatus(c, p, installedCount, cold)
			}
			if len(rows) == 0 && !p.loading && p.inventoryError == "" {
				ui.Text(c, i18n.Text("picker.noMatches")).Size(12).Secondary().Layout(layout.PadVH(6, 10))
			}
		}, layout.Pad(6), layout.MinW(0))
	}, layout.H(height))
	if changed {
		rowsBox.ScrollTo(0, 0)
	}
	if move != 0 || changed && selected.missing {
		revealHeight := float64(pickerRowHeight)
		if selected.missing {
			revealHeight += pickerInstallHeight
		}
		rowsBox.Reveal(revealY, revealHeight)
	}
	if chat && p.choice.Surface == "chat" && agent.ChatNeedsTrust(p.choice.AgentID) {
		ui.Row(c, func() { ui.Checkbox(c, i18n.Text("picker.trustDirectory"), &p.trusted) }, layout.H(34), layout.Middle(), layout.PadVH(0, 14))
	}
	pickerDivider(c)
	ui.Row(c, func() {
		pickerKey(c, "↑↓", i18n.Text("picker.select"))
		enterLabel := i18n.Text("picker.open")
		if selected.missing {
			enterLabel = i18n.Text("picker.install")
		}
		pickerKey(c, "⏎", enterLabel)
		if chat {
			pickerKey(c, "⌘⏎", i18n.Text("picker.openOtherView"))
		}
		ui.Row(c, func() {}, layout.Grow(1))
		if chat {
			ui.Segmented(c, &p.choice.Surface, []ui.Option{{Value: "terminal", Label: i18n.Text("chat.surfaceTerminal")}, {Value: "chat", Label: i18n.Text("chat.surfaceChat")}}).Size(ui.Small).Changed()
		} else if selected.key == "shell" || selected.item.Tool.ID != "" {
			ui.Text(c, i18n.Text("chat.surfaceTerminal")).Size(12).Secondary()
		}
	}, layout.H(38), layout.Middle(), layout.Gap(10), layout.PadVH(0, 12)).Bg(c.Theme.ItemHoverBg)
}

func (w *Window) drawPickerInventoryStatus(c *ui.Context, p *agentPicker, count int, cold bool) float64 {
	ui.Row(c, func() {
		ui.Text(c, i18n.Text(pickerInstalledGroup)).Size(11.5).Weight(text.Semibold).Secondary()
		if count > 0 {
			ui.Text(c, fmt.Sprintf("· %d", count)).Size(11.5).Secondary()
		}
		if p.loading {
			ui.Row(c, func() {}, layout.Grow(1))
			ui.Spin(c).IndicatorSize(12).Wrap(nil)
			ui.Text(c, i18n.Text("picker.checking")).Size(11.5).Secondary()
		}
	}, layout.H(22), layout.Middle(), layout.Gap(6), layout.PadVH(0, 10))
	switch {
	case cold:
		fill := c.Theme.ItemHoverBg
		if !c.ReduceMotion() {
			now := c.Now()
			phase := float64(now.UnixMilli()%1600) / 1600
			fill = theme.Mix(fill, c.Theme.BorderSecondary, .26+.18*math.Sin(phase*2*math.Pi))
			c.WakeAt(now.Add(40 * time.Millisecond))
		}
		for range 3 {
			ui.Row(c, func() {
				ui.Row(c, func() {}, layout.W(24), layout.H(24)).Bg(fill).Radius(6)
				ui.Row(c, func() {}, layout.W(94), layout.H(10)).Bg(fill).Radius(4)
				ui.Row(c, func() {}, layout.W(48), layout.H(10)).Bg(fill).Radius(4)
			}, layout.H(pickerRowHeight), layout.Middle(), layout.Gap(10), layout.PadVH(0, 10)).
				Semantics(a11y.RoleStatus, i18n.Text("picker.checkingPlaceholder"))
		}
		return 22 + 3*pickerRowHeight
	case p.inventoryError != "":
		ui.Row(c, func() {
			ui.Text(c, i18n.Text("picker.checkFailed")).Size(12).Secondary()
			problem := chatProblemText(p.inventoryError)
			ui.Tooltip(c, problem, func() {
				ui.Text(c, problem).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
			})
			if ui.Button(c, i18n.Text("chat.retry")).Small().Text().Clicked() {
				w.requestAgentPickerInventory(true)
			}
		}, layout.H(pickerRowHeight), layout.Middle(), layout.Gap(6), layout.PadVH(0, 10))
		return 22 + pickerRowHeight
	}
	return 22
}

func (w *Window) pickerLocation(c *ui.Context, p *agentPicker) {
	scope := p.scope
	name := i18n.Text("picker.local")
	if h := w.state.SSHHost(scope.Host); h != nil {
		name = h.Name
	}
	label := name + " · " + compactPickerLocation(homePath(w.home, scope.Directory), 17)
	locationIcon := lucide.House
	if scope.Host != "local" {
		locationIcon = lucide.Server
	}
	if scope.Directory == "" {
		label = name
	}
	targets := []pickerScope{{Session: scope.Session, Directory: w.defaultDirectory(), Host: "local", NewSession: scope.NewSession}}
	options := []ui.MenuItem{{Key: "0", Label: i18n.Text("picker.localDirectory", "directory", homePath(w.home, targets[0].Directory)), Icon: lucide.House}}
	if !scope.NewSession && w.remoteToolsAvailable() {
		if session := w.state.Session(scope.Session); session != nil {
			for _, tab := range session.Tabs {
				if tab.Kind != model.SSHTab {
					continue
				}
				h := w.state.SSHHost(tab.HostID)
				if h == nil {
					continue
				}
				dir := ""
				if len(tab.Panes) > 0 {
					dir = tab.Panes[0].CurrentDir
				}
				options = append(options, ui.MenuItem{Key: fmt.Sprint(len(targets)), Label: h.Name + " · " + dir, Icon: lucide.Server})
				targets = append(targets, pickerScope{Session: scope.Session, Directory: dir, Host: tab.HostID, Tab: tab.ID})
			}
		}
	}
	selection := dismissibleDropdown(c, ui.Dropdown(c, options).Trigger(ui.TriggerClick), func() {
		ui.Row(c, func() {
			ui.Icon(c, locationIcon).Size(13).Color(c.Theme.TextSecondary)
			ui.Text(c, label).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0))
			ui.Icon(c, lucide.ChevronDown).Size(12).Color(c.Theme.TextSecondary)
		}, layout.MaxW(205), layout.H(25), layout.Middle(), layout.Gap(5), layout.PadVH(0, 7), layout.Shrink(0)).
			Border(1, c.Theme.BorderSecondary).Radius(6).Clip()
	}).Clicked()
	var index int
	if _, err := fmt.Sscan(selection, &index); err != nil || index < 0 || index >= len(targets) || targets[index] == p.scope {
		return
	}
	w.openAgentPicker(targets[index])
}

func compactPickerLocation(location string, limit int) string {
	runes := []rune(location)
	if len(runes) <= limit {
		return location
	}
	return "…" + string(runes[len(runes)-limit+1:])
}

func (w *Window) activatePickerRow(p *agentPicker, row agentPickerRow, alternate bool) {
	switch {
	case row.key == "ssh-hosts":
		if len(w.state.SSHHosts) == 0 {
			p.open = false
			w.openSettingsSection(hostsSection)
			w.beginSSHHost(model.SSHHost{})
			return
		}
		p.chooseSSHHost, p.focus, p.query, p.selected = true, true, "", ""
	case row.key == "ssh-back":
		p.chooseSSHHost, p.focus, p.query, p.selected = false, true, "", "shell"
	case row.sshHost != "":
		p.open = false
		if host := w.state.SSHHost(row.sshHost); host != nil && !host.HasSSH() {
			w.openSFTPHost(host.ID)
		} else {
			w.runSSHEntry("ssh-tab:" + row.sshHost)
		}
	case row.key == "remote-files" || row.key == "remote-git":
		p.open = false
		kind := model.SFTPTab
		if row.key == "remote-git" {
			kind = model.GitTab
		}
		w.openRemoteTabFrom(kind, nil, p.scope.Tab)
	case row.key == "uninstalled":
		p.showMissing = true
		p.selected = ""
	case row.missing:
		w.installToolFromPicker(p, row.item.Tool.ID)
	case row.key == "files" || row.key == "git" || row.key == "custom":
		p.open = false
		w.runTabCreation(row.key)
	default:
		choice := p.choice
		if alternate {
			if choice.Surface == "chat" {
				choice.Surface = "terminal"
			} else {
				choice.Surface = "chat"
			}
		}
		if agent.ChatNeedsTrust(choice.AgentID) && choice.Surface == "chat" && !p.trusted {
			p.choice.Surface = "chat"
			p.problem = localizedChatProblem("picker.confirmWorkingDirectory")
			return
		}
		w.launchAgentChoice(p.scope, choice)
	}
}

func pickerDivider(c *ui.Context) {
	ui.Row(c, func() {}, layout.H(1)).Bg(c.Theme.BorderSecondary)
}

func pickerKey(c *ui.Context, key, label string) {
	ui.Row(c, func() {
		ui.Row(c, func() { ui.Text(c, key).Size(11).Secondary() }, layout.H(18), layout.Middle(), layout.PadVH(0, 5)).
			Border(1, c.Theme.BorderSecondary).Radius(4)
		ui.Text(c, label).Size(11.5).Secondary()
	}, layout.Middle(), layout.Gap(4))
}

func (w *Window) drawPickerRow(c *ui.Context, row agentPickerRow, selected bool, surface, query string) bool {
	fileAction := false
	b := ui.Row(c, func() {
		pickerIcon(c, row)
		ui.Row(c, func() {
			pickerLabel(c, row.label, query)
			if row.detail != "" {
				ui.Text(c, row.detail).Size(12).Secondary().NoWrap()
			}
		}, layout.Grow(1), layout.MinW(0), layout.Middle(), layout.Gap(7)).Clip()
		if host := w.state.SSHHost(row.sshHost); host != nil {
			w.sshHostDot(c, host.ID)
			if host.HasSSH() && w.remoteToolsAvailable() {
				fileAction = ui.Button(c, i18n.Text("picker.remoteFiles")).Text().Small().Icon(lucide.FolderOpen).
					A11yLabel(i18n.Text("picker.remoteFilesForHost", "host", host.Name)).Clicked()
				if fileAction {
					w.agentPicker.open = false
					w.openSFTPHost(host.ID)
				}
			}
			if host.Production {
				ui.Tag(c, i18n.Text("picker.production")).Color("destructive").Size(ui.Small)
			}
		}
		switch {
		case row.missing:
			ui.Tag(c, i18n.Text("picker.group.uninstalled")).Color("outline").Size(ui.Small)
		case row.key == "uninstalled":
			ui.Icon(c, lucide.ChevronRight).Size(14).Color(c.Theme.TextSecondary)
		case row.recent && selected:
			if surface == "chat" {
				ui.Tag(c, i18n.Text("chat.surfaceChat")).Color("outline").Size(ui.Small)
			} else {
				ui.Tag(c, i18n.Text("chat.surfaceTerminal")).Color("outline").Size(ui.Small)
			}
		case row.key == "shell":
			ui.Text(c, i18n.Text("chat.surfaceTerminal")).Size(12).Secondary()
		case row.item.Tool.ID != "":
			mode := i18n.Text("chat.surfaceTerminal")
			if w.agentPicker.scope.Host == "local" && w.chatPickerCapable(row.item.Tool.ID) {
				mode = i18n.Text("picker.terminalAndChat")
			}
			ui.Text(c, mode).Size(12).Secondary()
		}
		if selected && row.key != "uninstalled" {
			ui.Text(c, "⏎").Size(12).Secondary()
		}
	}, layout.H(pickerRowHeight), layout.Middle(), layout.Gap(10), layout.PadVH(0, 10), layout.MinW(0)).
		Radius(7).Semantics(a11y.RoleButton, row.label).A11yState(a11y.Selectable)
	action := b.Focusable(input.CursorPointer)
	if selected {
		b.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
	} else if action.Hovered {
		b.Bg(c.Theme.ItemHoverBg)
	}
	return action.Clicked && !fileAction
}

func pickerLabel(c *ui.Context, label, query string) {
	query = strings.ToLower(strings.TrimSpace(query))
	lower := strings.ToLower(label)
	if i := strings.Index(lower, query); query != "" && i >= 0 && len(lower) == len(label) {
		ui.RichText(c, ui.Span{Text: label[:i]}, ui.Span{Text: label[i : i+len(query)], Bold: true}, ui.Span{Text: label[i+len(query):]}).
			Size(13.5).Pre().Layout(layout.H(20))
	} else {
		ui.Text(c, label).Size(13.5).NoWrap().Ellipsis()
	}
}

func pickerIcon(c *ui.Context, row agentPickerRow) {
	if row.icon != nil {
		ui.Row(c, func() {
			ui.Icon(c, row.icon).Size(16).Color(c.Theme.TextSecondary)
		}, layout.Size(24, 24), layout.Center(), layout.Middle(), layout.Shrink(0))
		return
	}
	agentBadge(c, agent.ID(row.key), 24)
}

func (w *Window) drawPickerInstall(c *ui.Context, p *agentPicker, row agentPickerRow) {
	preview := w.pickerInstallPreview(p, row.item.Tool.ID)
	message := i18n.Text("picker.checkingInstallCommands")
	if preview.problem != "" {
		message = chatProblemText(preview.problem)
	} else if preview.plan != nil {
		message = preview.plan.CommandLabel()
	}
	ui.Column(c, func() {
		ui.Text(c, i18n.Text("picker.installExplanation", "program", row.item.Tool.Program)).
			Size(12).Secondary()
		if preview.plan == nil {
			ui.Text(c, message).Size(12).Secondary().NoWrap().Ellipsis()
		} else {
			ui.Tooltip(c, preview.plan.Preview(), func() {
				ui.RichText(c, ui.Span{Text: message, Mono: true}).Size(12).Color(c.Theme.TextSecondary).Pre()
			})
		}
		ui.Row(c, func() {
			if ui.Button(c, i18n.Text("picker.installShortcut")).Small().Primary().Disabled(preview.plan == nil || w.agentTools.pending).Clicked() {
				w.installToolFromPicker(p, row.item.Tool.ID)
			}
			if ui.Button(c, i18n.Text("picker.openDocs")).Small().Clicked() && w.manager != nil {
				w.manager.app.Post(func() {
					if err := shell.OpenURL(w.manager.app, row.item.Tool.Docs); err != nil {
						p.problem = err.Error()
						w.invalidate()
					}
				})
			}
			if ui.Button(c, i18n.Text("picker.checkAgain")).Small().Text().Disabled(p.loading).Clicked() {
				w.requestAgentPickerInventory(true)
			}
		}, layout.Gap(6))
	}, layout.Margin(geom.Insets{Left: 44, Right: 10, Top: 4, Bottom: 6}), layout.H(pickerInstallHeight-10), layout.PadVH(8, 10), layout.Gap(4)).
		Bg(c.Theme.ItemHoverBg).Border(1, c.Theme.BorderSecondary).Radius(8)
}
