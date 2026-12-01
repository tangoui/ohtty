package window

import (
	"math"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type tabDrag struct {
	id     string
	start  geom.Point
	moving bool
}

type tabBounds struct {
	id   string
	rect geom.Rect
}

func (w *Window) tabbar(c *ui.Context) *model.Session {
	var bounds []tabBounds
	var session *model.Session
	ui.Row(c, func() {
		session = w.state.Session(w.view.session)
		var titles map[string]string
		if session != nil {
			w.syncInspection(session, w.currentTab(session))
			titles = w.tabTitles(*session)
		}
		if w.sidebarCollapsed {
			if windowAppearance().TitleBar != 0 {
				// The compact sidebar is narrower than the native title buttons.
				ui.Row(c, func() {}, layout.W(32), layout.Shrink(0))
			}
			toolButton(c, icon.PanelLeft, "展开侧栏", false, w.toggleSidebar)
		}
		tabs := ui.ScrollH(c, func() {
			ui.Row(c, func() {
				for _, id := range slices.Clone(w.tabs.ids) {
					if tab := session.Tab(id); tab != nil {
						ui.Key(c, id, func() { bounds = append(bounds, w.drawTab(c, *session, *tab, titles[id])) })
					}
				}
			}, layout.H(32), layout.Middle(), layout.Gap(3))
		}, layout.Fill(), layout.H(32), layout.MinW(0))
		tabs.Semantics(a11y.RoleTabList, "会话标签")
		w.scrollActiveTab(tabs, bounds)
		w.finishTabDrag(c, tabs, bounds)
		w.tabOverflow(c)
		session = w.state.Session(w.view.session)
		if session != nil {
			w.tabCreationControls(c)
			if current := w.currentTab(session); current != nil && current.Kind == model.SSHTab && w.remoteToolsAvailable() {
				toolButton(c, lucide.ArrowLeftRight, "SSH 端口转发", false, w.showForwards)
			}
			dir := homePath(w.home, w.sessionDirectory(*session))
			title := w.sessionTitle(*session)
			if dir != title {
				title += " · " + dir
			}
			if branch := w.sessionBranch(*session); branch != "" {
				title += " · ⎇ " + branch
			}
			ui.Tooltip(c, w.sessionLocation(*session), func() {
				ui.Text(c, title).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Ellipsis().
					Layout(layout.MinW(0), layout.MaxW(148), layout.Margin(geom.Insets{Right: 8}))
			})
		}
	}, layout.H(workspaceTitleHeight), layout.Gap(4), layout.Middle(),
		layout.Padding(geom.Insets{Left: 12, Right: 12, Bottom: titleControlBottomInset()}))
	return session
}

func (w *Window) tabTitle(s model.Session, tab model.Tab) string {
	if tab.Name != "" {
		return tab.Name
	}
	switch tab.Kind {
	case model.SSHTab:
		name := tab.HostID
		if host := w.state.SSHHost(tab.HostID); host != nil {
			name = host.Name
		}
		if len(tab.Panes) > 0 && tab.Panes[0].CurrentDir != "" {
			name += " · " + inspectLabel(tab.Panes[0].CurrentDir)
		}
		return name
	case model.SFTPTab:
		return "远程文件 · " + inspectLabel(tab.Directory)
	case model.FilesTab:
		name := filepath.Base(tab.Directory)
		if homePath(w.home, tab.Directory) == "~" {
			name = "~"
		}
		return "文件 · " + inspectLabel(name)
	case model.GitTab:
		if branch := w.gitSummaries[tab.ID].branch; branch != "" {
			return "Git · " + branch
		}
		return "Git · " + inspectLabel(filepath.Base(tab.Directory))
	}
	if len(tab.Panes) == 0 {
		return "终端"
	}
	pane := &tab.Panes[0]
	if w.view.tab == tab.ID {
		if current := s.Pane(w.view.pane); current != nil {
			pane = current
		}
	}
	return paneCaption(s, *pane)
}

func tabKindIcon(kind model.TabKind) *icon.Icon {
	switch kind {
	case model.SSHTab:
		return lucide.Server
	case model.FilesTab, model.SFTPTab:
		return lucide.Folder
	case model.GitTab:
		return lucide.GitBranch
	default:
		return lucide.Terminal
	}
}

func (w *Window) tabTitles(session model.Session) map[string]string {
	titles := make(map[string]string, len(session.Tabs))
	reserved := make(map[string]bool, len(session.Tabs))
	for _, tab := range session.Tabs {
		title := w.tabTitle(session, tab)
		titles[tab.ID], reserved[title] = title, true
	}
	next := make(map[string]int)
	for _, tab := range session.Tabs {
		base := titles[tab.ID]
		if next[base] == 0 {
			next[base] = 2
			continue
		}
		for {
			title := base + " " + strconv.Itoa(next[base])
			next[base]++
			if !reserved[title] {
				titles[tab.ID], reserved[title] = title, true
				break
			}
		}
	}
	return titles
}

func (w *Window) drawTab(c *ui.Context, s model.Session, entry model.Tab, title string) tabBounds {
	state := w.sessionAppearance(model.Session{Panes: entry.Panes})
	id := entry.ID
	tab := ui.Div(c, layout.Dir(layout.Row), layout.H(26), layout.MinW(72), layout.MaxW(164), layout.Shrink(0), layout.Middle(), layout.Gap(6), layout.PadVH(0, 10))
	tab.Semantics(a11y.RoleTab, title).A11yState(a11y.Selectable)
	tab.A11y(func(node *a11y.Node) {
		if entry.Kind == model.SSHTab {
			for _, pane := range entry.Panes {
				if view := w.sshPanes[pane.ID]; view != nil && view.state.Stage != "ready" {
					node.Description = view.state.Message
					return
				}
			}
		} else if entry.Kind == model.GitTab {
			node.Description = strconv.Itoa(w.gitSummaries[id].count) + " 项改动"
		} else if entry.IsTerminal() {
			node.Description = state.label
		}
	})
	interaction := tab.Focusable(input.CursorPointer)
	bounds := tab.Rect()
	pointer, _ := c.Pointer()
	if interaction.PressedNow {
		w.tabDrag = tabDrag{id: id, start: pointer}
	}
	if w.tabDrag.id == id && c.Dragging(tab.ID()) && math.Abs(float64(pointer.X-w.tabDrag.start.X)) > ui.DragSlop {
		w.tabDrag.moving = true
	}
	close := false
	tab.Body(func() {
		ui.Icon(c, tabKindIcon(entry.Kind)).Size(14).Color(c.Theme.TextSecondary)
		if w.renameTabID == id {
			field := ui.Input(c, &w.renameTabName).A11yLabel("标签页名称").Layout(layout.Fill(), layout.MinW(0))
			if w.renameTabFocus {
				field.Focus()
				w.renameTabFocus = false
			}
			if field.Submitted() {
				w.call(ipc.Control{Op: "renameTab", SessionID: s.ID, TabID: id, Name: w.renameTabName}, nil)
				w.renameTabID = ""
			}
			for _, key := range c.KeysFor(field.ID()) {
				if key.Down && key.Key == input.KeyEscape {
					w.renameTabID = ""
				}
			}
		} else {
			// Center the x-height within the pill instead of the font line box.
			label := ui.Text(c, title).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0),
				layout.Margin(geom.Insets{Bottom: 2}))
			if w.tabs.active == id {
				label.Weight(text.Medium)
			} else {
				label.Secondary()
			}
		}
		if state.projectBadge() {
			state.marker(c)
		}
		if count := w.gitSummaries[id].count; entry.Kind == model.GitTab && count > 0 {
			ui.Tag(c, strconv.Itoa(count)).Size(ui.Small).Color("secondary")
		}
		if w.tabs.active == id || interaction.Hovered || interaction.Focused {
			close = ui.IconButton(c, icon.Close, "关闭标签 "+title).Size(14, 10).NoHoverBg().Clicked()
		} else {
			ui.Row(c, func() {}, layout.W(14), layout.Shrink(0))
		}
	})
	switch {
	case w.tabs.active == id:
		tab.A11yState(a11y.Selected).Bg(activeTabBackground(c.Theme))
		if !c.Theme.Dark {
			tab.Border(1, theme.RGBA(0, 0, 0, .08)).
				Shadow([]paint.Shadow{{Y: 1, Blur: 2, Color: theme.RGBA(0, 0, 0, .04)}})
		}
	case interaction.Hovered:
		if c.Theme.Dark {
			tab.Bg(theme.RGBA(255, 255, 255, .05))
		} else {
			tab.Bg(theme.RGBA(0, 0, 0, .04))
		}
	}
	if w.tabDrag.id == id && w.tabDrag.moving {
		tab.Bg(c.Theme.ItemSelectedBg)
	}
	if interaction.FocusVisible {
		tab.Border(1, c.Theme.FocusRing)
	}
	tab.Radius(7)
	if point, ok := c.ContextMenuFor(tab.ID()); ok {
		items := []ui.MenuItem{
			{Key: "rename", Label: "重命名"},
			{Key: "duplicate", Label: "复制为新标签页", Disabled: entry.Kind == model.GitTab || entry.Kind == model.SSHTab},
			{Key: "close", Label: "关闭标签"},
			{Key: "other", Label: "关闭其他标签", Disabled: len(w.tabs.ids) < 2},
			{Key: "right", Label: "关闭右侧标签", Disabled: slices.Index(w.tabs.ids, id) == len(w.tabs.ids)-1},
			{Key: "locate", Label: "在侧栏中定位会话"},
		}
		ui.ContextMenuAt(c, tab.ID(), point, items, func(key string) {
			switch key {
			case "rename":
				w.renameTabID, w.renameTabName, w.renameTabFocus = id, w.tabTitle(s, entry), true
			case "duplicate":
				w.call(ipc.Control{Op: "duplicateTab", SessionID: s.ID, TabID: id}, func(r ipc.Result) {
					w.activateTabLocally(r.TabID)
					w.setPane(r.PaneID)
				})
			case "close":
				w.closeTab(id)
			case "other":
				w.closeOtherTabs(id)
			case "right":
				w.closeTabsRight(id)
			case "locate":
				w.revealSession(s)
			}
		})
	}
	if close || c.MiddlePressed(tab.ID()) {
		w.closeTab(id)
	} else if interaction.Clicked && !w.tabDrag.moving {
		if interaction.Clicks == 2 {
			w.renameTabID, w.renameTabName, w.renameTabFocus = id, w.tabTitle(s, entry), true
		} else if w.tabs.active != id {
			w.selectTab(id)
		}
	}
	return tabBounds{id: id, rect: bounds}
}

const workspaceTitleHeight = 38

func titleControlBottomInset() float32 {
	if windowAppearance().TitleBar != 0 {
		return 6 // macOS places the traffic-light center 16 pt from the content top.
	}
	return 0
}

func activeTabBackground(th *theme.Theme) theme.Color {
	if th.Dark {
		return theme.RGBA(255, 255, 255, .10)
	}
	return theme.Hex("#ffffff")
}

func (w *Window) finishTabDrag(c *ui.Context, scroll *ui.ScrollBox, bounds []tabBounds) {
	if w.tabDrag.id == "" {
		return
	}
	for _, event := range c.PointerEvents() {
		if event.Kind == input.Cancel {
			w.tabDrag = tabDrag{}
			return
		}
		if event.Kind != input.Release || event.Button != input.ButtonLeft {
			continue
		}
		drag := w.tabDrag
		w.tabDrag = tabDrag{}
		if !drag.moving || !scroll.Rect().Contains(event.Pos) {
			return
		}
		for _, tab := range bounds {
			if tab.rect.Contains(event.Pos) {
				if drag.id != tab.id {
					w.call(ipc.Control{Op: "moveTab", SessionID: w.view.session, TabID: drag.id, NodeID: tab.id}, nil)
				}
				return
			}
		}
	}
}

func (w *Window) scrollActiveTab(scroll *ui.ScrollBox, bounds []tabBounds) {
	view := scroll.Rect()
	if !w.tabScrollActive || view.W == 0 {
		return
	}
	for _, tab := range bounds {
		if tab.id != w.tabs.active || tab.rect.W == 0 {
			continue
		}
		offset, _ := scroll.PaintedOffset()
		if tab.rect.X < view.X {
			scroll.ScrollTo(offset+float64(tab.rect.X-view.X), 0)
		}
		if end := tab.rect.X + tab.rect.W; end > view.X+view.W {
			scroll.ScrollTo(offset+float64(end-view.X-view.W), 0)
		}
		w.tabScrollActive = false
		return
	}
}

func (w *Window) tabOverflow(c *ui.Context) {
	items := make([]ui.MenuItem, 0, len(w.tabs.ids))
	session := w.state.Session(w.view.session)
	if session != nil {
		titles := w.tabTitles(*session)
		for _, id := range w.tabs.ids {
			if entry := session.Tab(id); entry != nil {
				items = append(items, ui.MenuItem{Key: id, Label: titles[id], Icon: tabKindIcon(entry.Kind)})
			}
		}
	}
	selection := ui.Dropdown(c, items).Trigger(ui.TriggerClick).MaxHeight(max(100, c.Size().H-workspaceTitleHeight-24)).Body(func() {
		ui.Disabled(c, len(items) == 0, func() { ui.IconButton(c, icon.Down, "全部打开的标签").Size(26, 13) })
	}).Clicked()
	if selection != "" {
		w.selectTab(selection)
	}
}

func (w *Window) tabCreationControls(c *ui.Context) {
	disabled := w.client == nil || w.busy
	toolButton(c, lucide.Plus, "新建标签页", disabled, func() { w.createTab(model.Command{Kind: model.Shell}) })
	items := w.tabCreationItems()
	choice := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Body(func() {
		ui.Disabled(c, disabled, func() {
			ui.Tooltip(c, "新建标签页选项", func() { ui.IconButton(c, lucide.ChevronDown, "新建标签页选项").Size(18, 11) })
		})
	}).Clicked()
	w.runTabCreation(choice)
}

func (w *Window) tabCreationItems() []ui.MenuItem {
	supported := w.client != nil && w.client.Welcome.Capabilities&ipc.TypedTabsV1 != 0
	items := []ui.MenuItem{
		{Key: "shell", Label: "新建终端", Icon: lucide.Terminal, Shortcut: "⌘T"},
		{Key: "claude", Label: "新建 Claude", Icon: lucide.Terminal},
		{Key: "codex", Label: "新建 Codex", Icon: lucide.Terminal},
		{Key: "custom", Label: "自定义命令…", Icon: lucide.Terminal},
		{Divider: true},
		{Key: "files", Label: "打开文件", Icon: lucide.Folder, Shortcut: "⌘⇧E", Disabled: !supported},
		{Key: "git", Label: "打开 Git", Icon: lucide.GitBranch, Shortcut: "⌘⇧G", Disabled: !supported},
	}
	if w.remoteToolsAvailable() {
		items = append(items, ui.MenuItem{Key: "remote-files", Label: "打开远程文件", Icon: lucide.Folder, Children: w.sshMenuItems("sftp:")})
	}
	if w.supportsSSH() {
		items = append(items, ui.MenuItem{Key: "ssh", Label: "连接 SSH 主机", Icon: lucide.Server, Children: w.sshMenuItems("ssh-tab:")})
	}
	return items
}

func (w *Window) runTabCreation(choice string) {
	if w.runSSHEntry(choice) {
		return
	}
	switch choice {
	case "shell", "claude", "codex":
		w.createTab(model.Command{Kind: model.CommandKind(choice)})
	case "custom":
		w.customOpen, w.customFocus, w.customTab = true, true, true
	case "files":
		w.openInspectionTab(model.FilesTab, nil)
	case "remote-files":
		w.openRemoteTab(model.SFTPTab, nil)
	case "git":
		w.openInspectionTab(model.GitTab, nil)
	}
}

func (w *Window) revealSession(session model.Session) {
	if w.sidebarCollapsed {
		w.toggleSidebar()
	}
	group := session.GroupID
	if w.sessionAppearance(session).attention {
		group = "attention"
	}
	if value := w.state.Group(group); value != nil && value.Collapsed {
		w.call(ipc.Control{Op: "toggleGroup", GroupID: group}, nil)
	}
	w.locateSession = session.ID
	w.showSession(session.ID)
}

func (w *Window) closeCurrentPane() {
	if tab := w.currentTab(w.state.Session(w.view.session)); tab != nil && !tab.IsTerminal() {
		w.closeTab(tab.ID)
		return
	}
	w.closePane(w.view.pane)
}

func (w *Window) closePane(pane string) {
	session := w.state.Session(w.view.session)
	if session == nil {
		return
	}
	active := w.currentTab(session)
	if active != nil && len(active.Panes) == 1 {
		w.closeTab(active.ID)
		return
	}
	if current := session.Pane(pane); current != nil && current.Status == model.Running {
		w.closePaneID, w.closePaneOpen = pane, true
		w.invalidate()
		return
	}
	w.closePaneNow(pane)
}

func (w *Window) closePaneNow(pane string) {
	w.call(ipc.Control{Op: "closePane", SessionID: w.view.session, PaneID: pane}, func(ipc.Result) { w.focusPending = true })
}
