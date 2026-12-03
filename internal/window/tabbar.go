package window

import (
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/clipboard"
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
	id      string
	rect    geom.Rect
	members []string
}

func (w *Window) tabbar(c *ui.Context) *model.Session {
	if w.tabRenamePending.TabID != "" && w.client != nil && !w.busy {
		w.call(w.tabRenamePending, nil)
		w.tabRenamePending = ipc.Control{}
	}
	var bounds []tabBounds
	var session *model.Session
	ui.Row(c, func() {
		session = w.state.Session(w.view.session)
		var entries []conversationTab
		var titles map[string]string
		if session != nil {
			w.syncInspection(session, w.currentTab(session))
			entries = w.conversationEntries(*session)
			titles = w.visibleTabTitles(*session, entries, false)
		}
		if w.sidebarCollapsed {
			if systemTrafficLights() {
				// The compact sidebar is narrower than the native title buttons.
				ui.Row(c, func() {}, layout.W(32), layout.Shrink(0))
			}
			w.sidebarSearchButton(c, 24)
			toolButton(c, icon.PanelLeft, i18n.Text("sidebar.expandSidebar"), false, w.toggleSidebar)
		}
		var tabs *ui.ScrollBox
		var strip *ui.Box
		inset := titleControlBottomInset()
		ui.ConfigProvider(c).Components(theme.Components{Scrollbar: theme.ScrollbarToken{
			TrackInset: 1, Thickness: 3, ThumbRadius: 1.5,
		}}).Body(func() {
			tabs = ui.ScrollH(c, func() {
				strip = ui.Row(c, func() {
					for _, entry := range entries {
						ui.Key(c, entry.id, func() { bounds = append(bounds, w.drawTab(c, *session, entry, titles[entry.id])) })
					}
				}, layout.H(workspaceTitleHeight-inset), layout.Middle(), layout.Gap(3),
					layout.Padding(geom.Insets{Left: tabLeadingGutter, Right: w.tabScrollTail}))
			}, layout.Shrink(1), layout.H(workspaceTitleHeight), layout.MinW(0),
				layout.Self(layout.AlignStart), layout.Margin(geom.Insets{Bottom: -inset}))
		})
		// The rest of the row moves the window (window_frame.go).
		titleDragArea(c, workspaceTitleHeight-inset)
		tabs.Semantics(a11y.RoleTabList, i18n.Text("sidebar.sessionTabs"))
		w.wheelTabs(c, tabs)
		w.alignTabScroll(c, tabs, bounds)
		if strip != nil {
			w.paintTabLeadingFade(c, strip, tabs)
		}
		w.finishTabDrag(c, tabs, bounds)
		session = w.state.Session(w.view.session)
		if session != nil {
			if current := w.currentTab(session); current != nil && current.Kind == model.SSHTab && w.remoteToolsAvailable() {
				toolButton(c, lucide.ArrowLeftRight, i18n.Text("sidebar.sshPortForwarding"), false, w.showForwards)
			}
			w.tabOverflow(c)
			w.tabCreationControls(c)
		}
		windowControls(c, workspaceTitleHeight)
	}, layout.H(workspaceTitleHeight), layout.Gap(4), layout.Middle(),
		layout.Padding(geom.Insets{Left: 2, Right: titleRowEnd(c), Bottom: titleControlBottomInset()})).Bg(tabBarBackground(c.Theme))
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
		return i18n.Text("sidebar.remoteFilesPath", "path", inspectLabel(tab.Directory))
	case model.ChatTab:
		conversation := w.state.Conversations[tab.ConversationID]
		if conversation.Title != "" {
			return conversation.Title
		}
		if chat := w.chats[tab.ConversationID]; chat != nil && chat.title != "" {
			return chat.title
		}
		return i18n.Text("sidebar.newConversation")
	case model.FilesTab:
		name := filepath.Base(tab.Directory)
		if homePath(w.home, tab.Directory) == "~" {
			name = "~"
		}
		return i18n.Text("sidebar.filesPath", "path", inspectLabel(name))
	case model.GitTab:
		if branch := w.gitSummaries[tab.ID].branchLabel(); branch != "" {
			return "Git · " + branch
		}
		return "Git · " + inspectLabel(filepath.Base(tab.Directory))
	}
	if pane := w.tabCaptionPane(s, tab); pane != nil {
		return paneCaption(s, *pane)
	}
	return i18n.Text("sidebar.terminal")
}

func (w *Window) tabCaptionPane(session model.Session, tab model.Tab) *model.Pane {
	if len(tab.Panes) == 0 {
		return nil
	}
	if w.view.tab == tab.ID {
		if current := session.Pane(w.view.pane); current != nil {
			return current
		}
	}
	return &tab.Panes[0]
}

func tabKindIcon(kind model.TabKind) *icon.Icon {
	switch kind {
	case model.SSHTab:
		return lucide.Server
	case model.ChatTab:
		return lucide.MessageCircle
	case model.FilesTab, model.SFTPTab:
		return lucide.Folder
	case model.GitTab:
		return lucide.GitBranch
	default:
		return lucide.Terminal
	}
}

func (w *Window) tabTitles(session model.Session) map[string]string {
	return uniqueTabTitles(session, w.tabTitle)
}

func uniqueTabTitles(session model.Session, titleFor func(model.Session, model.Tab) string) map[string]string {
	titles := make(map[string]string, len(session.Tabs))
	reserved := make(map[string]bool, len(session.Tabs))
	for _, tab := range session.Tabs {
		title := titleFor(session, tab)
		titles[tab.ID], reserved[title] = title, true
	}
	next := make(map[string]int)
	for _, tab := range session.Tabs {
		base := titles[tab.ID]
		if tab.Kind == model.ChatTab && tab.Name == "" && base == i18n.Text("sidebar.newConversation") {
			continue
		}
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

func (w *Window) drawTab(c *ui.Context, s model.Session, projection conversationTab, title string) tabBounds {
	entry := projection.tab
	state := w.conversationStatus(projection)
	chatPane := w.tabChatPane(entry)
	movedToChat := slices.ContainsFunc(entry.Panes, func(pane model.Pane) bool {
		_, moved := w.paneChatDestination(pane)
		return moved
	})
	id := entry.ID
	rename := entry
	if projection.group != nil && projection.group.chat.ID != "" {
		rename = projection.group.chat
	}
	editing := w.renameTabID == id || w.renameTabID == rename.ID
	tab := ui.Div(c, layout.Dir(layout.Row), layout.H(tabPillHeight), layout.MinW(72), layout.MaxW(tabMaxWidth), layout.Shrink(0), layout.Middle(), layout.Gap(6))
	if !editing {
		tab.Style(layout.PadVH(0, 10))
	}
	tab.Semantics(a11y.RoleTab, title).A11yState(a11y.Selectable)
	tab.A11y(func(node *a11y.Node) {
		if projection.group != nil {
			node.Description = projection.shape() + " · " + state.label
		} else if entry.Kind == model.SSHTab {
			for _, pane := range entry.Panes {
				if view := w.sshPanes[pane.ID]; view != nil && view.state.Stage != "ready" {
					node.Description = view.state.Message
					return
				}
			}
		} else if entry.Kind == model.GitTab {
			node.Description = i18n.Count("sidebar.gitChangeCount", w.gitSummaries[id].count)
		} else if entry.IsTerminal() {
			node.Description = state.label
			if movedToChat {
				node.Description += " · " + i18n.Text("sidebar.movedToChat")
			} else if chatPane != "" {
				node.Description += " · " + i18n.Text("sidebar.canMoveToChat")
			}
		}
	})
	interaction := tab.Focusable(input.CursorPointer)
	bounds := tab.Rect()
	pointer, _ := c.Pointer()
	if !editing && interaction.PressedNow {
		w.tabDrag = tabDrag{id: id, start: pointer}
	}
	if w.tabDrag.id == id && c.Dragging(tab.ID()) && math.Abs(float64(pointer.X-w.tabDrag.start.X)) > ui.DragSlop {
		w.tabDrag.moving = true
	}
	close, menuAction := false, false
	tab.Body(func() {
		if editing {
			w.tabRenameInput(c, s, rename, title)
			return
		}
		w.workspaceTabIcon(c, projection, w.tabVisualAgent(s, projection), state)
		// The small title font's line box already centers its glyphs in the pill;
		// an extra bottom margin lifted the text 1pt above the pill's center.
		label := ui.Text(c, title).Size(c.Theme.FontSizeSM).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		if w.tabs.active == id {
			label.Weight(text.Weight(560))
		} else {
			label.Secondary()
		}
		if state.working {
			workingSpinner(c, state.label)
		}
		if entry.Kind == model.FilesTab && w.view.tab == id && w.inspection.files.editorDirty() {
			ui.Text(c, "●").Size(9).Color(c.Theme.Primary.Base)
		}
		if entry.Kind == model.SSHTab && w.remoteToolsAvailable() {
			menuAction = w.sshFileMenu(c, s, entry, title, true)
		}
		if count := w.gitSummaries[id].count; entry.Kind == model.GitTab && count > 0 {
			ui.Tag(c, strconv.Itoa(count)).Size(ui.Small).Color("secondary")
		}
		if count := w.sftpTransfers[sftpBadgeKey(s.ID, entry.HostID)]; entry.Kind == model.SFTPTab && count > 0 {
			ui.Tag(c, strconv.Itoa(count)).Size(ui.Small).Color("secondary")
		}
		if w.tabs.active == id || interaction.Hovered || interaction.Focused {
			close = ui.IconButton(c, icon.Close, i18n.Text("sidebar.closeNamedTab", "name", title)).Size(14, 10).NoHoverBg().Clicked()
		} else {
			ui.Row(c, func() {}, layout.W(14), layout.Shrink(0))
		}
	})
	if editing {
		if w.tabs.active == id {
			tab.A11yState(a11y.Selected)
		}
		return tabBounds{id: id, rect: bounds, members: projection.members()}
	}
	switch {
	case w.tabs.active == id:
		background := activeTabBackground(c.Theme)
		if accent := w.terminalAppearance().Accent; accent != "" && accent != windowAccents[0].color {
			background = theme.Mix(background, c.Theme.Primary.Base, .17)
		}
		tab.A11yState(a11y.Selected).Bg(background).Border(1, c.Theme.BorderSecondary).
			Shadow([]paint.Shadow{{Y: 1, Blur: 2, Color: theme.RGBA(0, 0, 0, .04)}})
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
		directory := w.tabDirectory(s, entry)
		items := []ui.MenuItem{
			{Key: "rename", Label: i18n.Text("sidebar.rename")},
			{Key: "duplicate", Label: i18n.Text("sidebar.duplicateAsNewTab"), Disabled: entry.Kind == model.GitTab || entry.Kind == model.SSHTab || entry.Kind == model.ChatTab},
			{Key: "close", Label: i18n.Text("sidebar.closeTab")},
			{Key: "other", Label: i18n.Text("sidebar.closeOtherTabs"), Disabled: len(w.tabs.ids) < 2},
			{Key: "right", Label: i18n.Text("sidebar.closeTabsToRight"), Disabled: slices.Index(w.tabs.ids, id) == len(w.tabs.ids)-1},
			{Key: "locate", Label: i18n.Text("sidebar.showSessionInSidebar")},
			{Key: "copyDirectory", Label: i18n.Text("sidebar.copyTabDirectory"), Disabled: directory == "" || w.manager == nil},
		}
		if entry.Kind == model.SSHTab && w.remoteToolsAvailable() {
			items = append([]ui.MenuItem{localizedRemoteFilesEntry(), {Divider: true}}, items...)
		}
		if projection.group != nil {
			items = slices.DeleteFunc(items, func(item ui.MenuItem) bool { return item.Key == "close" })
			items = append(append(w.conversationMenuItems(s, projection), ui.MenuItem{Divider: true}), items...)
		} else if pane := s.Pane(chatPane); pane != nil {
			provider := agent.ID(pane.Agent)
			if provider == "" {
				provider = agent.ID(pane.Command.AgentKind())
			}
			items = append([]ui.MenuItem{{Key: "fork", Label: i18n.Text("sidebar.forkConversation"), Icon: lucide.GitFork,
				Disabled: agent.SessionSupportFor(provider).Fork != agent.Supported}}, items...)
		}
		if projection.group == nil && chatPane != "" {
			items = append([]ui.MenuItem{
				w.terminalChatMenuItem(s, *s.Pane(chatPane), "chat", i18n.Text("sidebar.continueInChat"), "⌘⇧J"),
				{Key: "quote", Label: i18n.Text("sidebar.quoteInNewChat"), Icon: lucide.Quote},
				{Divider: true},
			}, items...)
		} else if projection.group == nil && entry.Kind == model.TerminalTab && len(entry.Panes) == 1 &&
			terminalChatRestriction(entry.Panes[0]) != "" {
			items = append([]ui.MenuItem{w.terminalChatMenuItem(s, entry.Panes[0], "chat", i18n.Text("sidebar.continueInChat"), "")}, items...)
		}
		contextMenuAt(c, tab.ID(), point, items, func(key string) {
			if projection.group != nil && (key == "fork" || key == "chat" || key == "terminal") {
				w.conversationAction(s, projection, key)
				return
			}
			switch key {
			case "openRemoteFiles":
				w.openSSHTabFiles(s, entry, "")
			case "fork":
				w.forkTerminalConversation(ipc.Control{SessionID: s.ID, TabID: id, PaneID: chatPane})
			case "chat":
				w.requestTerminalChat(s.ID, chatPane, "", true)
			case "quote":
				if draft, ok := w.terminalContextQuote(chatPane, title, ""); ok {
					w.openChatContext("", chatPane, s.Dir, "", draft)
				}
			case "rename":
				w.beginTabRename(rename.ID, title)
			case "duplicate":
				w.duplicateTab(s.ID, id)
			case "close":
				w.closeTab(id)
			case "other":
				w.closeOtherTabs(id)
			case "right":
				w.closeTabsRight(id)
			case "locate":
				w.revealSession(s)
			case "copyDirectory":
				if w.manager != nil && directory != "" {
					_ = clipboard.WriteText(w.manager.app, directory)
				}
			}
		})
	}
	if close || c.MiddlePressed(tab.ID()) {
		w.closeTab(id)
	} else if interaction.Clicked && !w.tabDrag.moving && !menuAction {
		if interaction.Clicks == 2 {
			w.beginTabRename(rename.ID, title)
		} else if w.tabs.active != id {
			w.selectTab(id)
		}
	}
	return tabBounds{id: id, rect: bounds, members: projection.members()}
}

func (w *Window) tabDirectory(session model.Session, tab model.Tab) string {
	if pane := session.Pane(w.view.pane); pane != nil && tab.ID == w.view.tab && pane.CurrentDir != "" {
		return pane.CurrentDir
	}
	if tab.Directory != "" {
		return tab.Directory
	}
	for _, pane := range tab.Panes {
		if pane.CurrentDir != "" {
			return pane.CurrentDir
		}
	}
	if tab.HostID != "" {
		return ""
	}
	return session.Dir
}

const (
	workspaceTitleHeight = 38
	tabPillHeight        = 28
	tabMaxWidth          = 180
	tabLeadingGutter     = 8
)

func titleControlBottomInset() float32 {
	if systemTrafficLights() {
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

// tabBarBackground keeps the white active tab visible where the light layout is almost white.
// macOS already uses a darker layout color in tuneWindowTheme.
func tabBarBackground(th *theme.Theme) theme.Color {
	if th.Dark || runtime.GOOS == "darwin" {
		return th.BgLayout
	}
	return theme.Mix(th.BgLayout, theme.Hex("#000000"), .03)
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
					for _, source := range bounds {
						if source.id == drag.id {
							w.call(ipc.Control{Op: "moveTab", SessionID: w.view.session,
								TabID: source.members[0], NodeID: tab.members[0], IDs: source.members}, nil)
							break
						}
					}
				}
				return
			}
		}
	}
}

// Keep the scroll viewport on a tab boundary. The tail is only as wide as
// needed to reveal the last tab without leaving a fragment at the leading edge.
func (w *Window) alignTabScroll(c *ui.Context, scroll *ui.ScrollBox, bounds []tabBounds) {
	view := scroll.Rect()
	if len(bounds) == 0 || view.W == 0 || bounds[len(bounds)-1].rect.W == 0 {
		return
	}
	painted, _ := scroll.PaintedOffset()
	offset, _ := scroll.Offset()
	tabStart := func(tab tabBounds) float64 {
		distance := tab.rect.X - view.X
		if c.IsRTL() {
			distance = view.Right() - tab.rect.Right()
		}
		return painted + float64(distance-tabLeadingGutter)
	}
	last := bounds[len(bounds)-1]
	minimumEnd := tabStart(last) + float64(tabLeadingGutter+last.rect.W-view.W)
	nextBoundary := func(want float64) float64 {
		for _, tab := range bounds {
			if start := tabStart(tab); start >= want-.5 {
				return max(0, start)
			}
		}
		return max(0, tabStart(last))
	}
	previousBoundary := func(want float64) float64 {
		for i := len(bounds) - 1; i >= 0; i-- {
			if start := tabStart(bounds[i]); start <= want+.5 {
				return max(0, start)
			}
		}
		return 0
	}
	end := nextBoundary(max(0, minimumEnd))
	tail := float32(end - max(0, minimumEnd))
	if math.Abs(float64(tail-w.tabScrollTail)) > .5 {
		w.tabScrollTail = tail
		c.Invalidate()
		return
	}

	target := w.renameTabID
	if target == "" && w.tabScrollActive {
		target = w.tabs.active
	}
	if target != "" {
		for _, tab := range bounds {
			if tab.id != target && !slices.Contains(tab.members, target) {
				continue
			}
			start := tabStart(tab)
			switch {
			case start < offset-.5:
				offset = start
			case start+float64(tabLeadingGutter+tab.rect.W) > offset+float64(view.W)+.5:
				offset = nextBoundary(start + float64(tabLeadingGutter+tab.rect.W-view.W))
			}
			w.tabScrollActive = false
			break
		}
	}
	aligned := nextBoundary(offset)
	if offset < painted-.5 {
		aligned = previousBoundary(offset)
	}
	aligned = min(aligned, end)
	if math.Abs(aligned-offset) > .5 || math.Abs(offset-painted) > .5 {
		scroll.ScrollTo(aligned, 0)
	}
}

func (w *Window) paintTabLeadingFade(c *ui.Context, strip *ui.Box, scroll *ui.ScrollBox) {
	offset, _ := scroll.PaintedOffset()
	if offset <= .5 {
		return
	}
	view := scroll.Rect()
	fade := geom.R(view.X, view.Y, tabLeadingGutter, workspaceTitleHeight-titleControlBottomInset())
	start, end := fade.X, fade.Right()
	if c.IsRTL() {
		fade.X = view.Right() - tabLeadingGutter
		start, end = fade.Right(), fade.X
	}
	background := tabBarBackground(c.Theme)
	edge := theme.Mix(background, c.Theme.TextSecondary, .12)
	strip.PaintOver(func(list *paint.List, _ geom.Rect) {
		list.Add(paint.LinearGradient{
			Rect: fade, P0: geom.Pt(start, fade.Y), P1: geom.Pt(end, fade.Y),
			From: edge, To: background,
		})
	})
}

func (w *Window) wheelTabs(c *ui.Context, tabs *ui.ScrollBox) {
	// Tango consumes DX through the scroll container before reaching this hit.
	// A vertical-only wheel falls through here because the strip has no Y range.
	tabs.Interact(input.CursorDefault)
	if dx, dy, ok := c.WheelFor(tabs.ID()); ok {
		if dx == 0 {
			dx = dy
		}
		if c.IsRTL() {
			dx = -dx
		}
		offset, _ := tabs.Offset()
		limit, _ := tabs.MaxOffset()
		tabs.ScrollTo(max(0, min(limit, offset+float64(dx))), 0)
	}
}

func (w *Window) beginTabRename(id, title string) {
	w.renameTabID, w.renameTabName, w.renameTabFocus = id, title, true
	w.focusPending = false
	w.invalidate()
}

func (w *Window) tabRenameInput(c *ui.Context, s model.Session, tab model.Tab, title string) {
	ui.ConfigProvider(c).Components(theme.Components{Input: theme.InputToken{
		ActiveShadowWidth: theme.ZeroPx,
		Shadow:            theme.NoShadow,
	}}).Body(func() {
		w.drawTabRenameInput(c, s, tab, title)
	})
}

func (w *Window) drawTabRenameInput(c *ui.Context, s model.Session, tab model.Tab, title string) {
	field := ui.Input(c, &w.renameTabName).Size(ui.Small).Prefix(tabKindIcon(tab.Kind)).A11yLabel(i18n.Text("sidebar.tabName"))
	if w.renameTabFocus {
		field.Focus().SelectAll()
		w.renameTabFocus = false
		c.Invalidate()
	}
	submitted := field.Submitted()
	font := c.ThemeFor(theme.CompInput).Components.Input.InputFontSizeSM
	width := text.Measure(w.renameTabName, text.Style{Size: font, FontFamily: c.Theme.FontFamily}, text.Options{NoWrap: true}).W + 42
	field.Layout(layout.H(tabPillHeight), layout.W(max(72, min(tabMaxWidth, width))), layout.Shrink(0))
	if field.Changed() {
		c.Invalidate()
	}
	if field.Focused() && c.Escape() {
		w.renameTabID = ""
		w.focusPending = true
		c.Invalidate()
		return
	}
	if !submitted && field.Focused() {
		return
	}
	w.renameTabID = ""
	if submitted {
		w.focusPending = true
	}
	if name := strings.TrimSpace(w.renameTabName); name != title && w.client != nil {
		w.tabRenamePending = ipc.Control{Op: "renameTab", SessionID: s.ID, TabID: tab.ID, Name: name}
	}
	c.Invalidate()
}

func (w *Window) tabOverflow(c *ui.Context) {
	items := make([]ui.MenuItem, 0, len(w.tabs.ids))
	session := w.state.Session(w.view.session)
	if session != nil {
		entries := w.conversationEntries(*session)
		titles := w.visibleTabTitles(*session, entries, false)
		for _, entry := range entries {
			items = append(items, ui.MenuItem{Key: entry.tab.ID, Label: titles[entry.id], Icon: tabKindIcon(entry.tab.Kind)})
		}
	}
	selection := dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick).MaxHeight(max(100, c.Size().H-workspaceTitleHeight-24)), func() {
		tabActionGroup(c, func() {
			ui.Disabled(c, len(items) == 0, func() {
				label := i18n.Text("sidebar.allOpenTabs")
				tabActionHalf(c, lucide.ChevronDown, label, label, 26)
			})
		})
	}).Clicked()
	if selection != "" {
		w.selectTab(selection)
	}
}

func (w *Window) tabCreationControls(c *ui.Context) {
	disabled := w.client == nil || w.busy
	tabActionGroup(c, func() {
		ui.Disabled(c, disabled, func() {
			if tabActionHalf(c, lucide.Plus, i18n.Text("sidebar.newTab"), w.newTabTooltip(), 28) {
				w.openNewTab()
			}
			ui.Div(c, layout.Size(1, 14), layout.Shrink(0)).Bg(c.Theme.BorderSecondary).A11yHidden()
			choose := func() bool {
				return tabActionHalf(c, lucide.ChevronDown, i18n.Text("sidebar.newTabOptions"), i18n.Text("sidebar.chooseShellOrAgent"), 22)
			}
			if w.agentToolsSupported() {
				if choose() {
					w.openAgentPicker(w.tabPickerScope())
				}
				return
			}
			choice := dismissibleDropdown(c, ui.Dropdown(c, w.tabCreationItems()).Trigger(ui.TriggerClick), func() {
				choose()
			}).Clicked()
			w.runTabCreation(choice)
		})
	})
}

func tabActionGroup(c *ui.Context, render func()) {
	group := ui.Div(c, layout.Dir(layout.Row), layout.H(tabPillHeight), layout.Shrink(0), layout.Middle()).
		Border(1, c.Theme.BorderSecondary).Radius(7)
	if group.Hovered() {
		group.Bg(c.Theme.ItemHoverBg)
	}
	group.Body(render)
}

func tabActionHalf(c *ui.Context, glyph *icon.Icon, name, tip string, width float32) bool {
	clicked := false
	ui.Tooltip(c, tip, func() {
		box := ui.Row(c, func() {
			ui.Icon(c, glyph).Size(14).Color(c.Theme.TextSecondary)
		}, layout.Size(width, tabPillHeight), layout.Center(), layout.Shrink(0)).
			Semantics(a11y.RoleButton, name)
		action := box.Focusable(input.CursorPointer)
		if action.FocusVisible {
			box.Border(1, c.Theme.FocusRing).Radius(6)
		}
		clicked = action.Clicked
	}).Placement("bottom")
	return clicked
}

func (w *Window) tabCreationItems() []ui.MenuItem {
	supported := w.client != nil && w.client.Welcome.Capabilities&ipc.TypedTabsV1 != 0
	items := []ui.MenuItem{
		{Key: "shell", Label: i18n.Text("sidebar.newTerminal"), Icon: lucide.Terminal},
		{Key: "claude", Label: i18n.Text("sidebar.newClaude"), Icon: lucide.Terminal},
		{Key: "codex", Label: i18n.Text("sidebar.newCodex"), Icon: lucide.Terminal},
		{Key: "custom", Label: i18n.Text("sidebar.customCommand"), Icon: lucide.Terminal},
		{Divider: true},
		{Key: "files", Label: i18n.Text("sidebar.openFiles"), Icon: lucide.Folder, Shortcut: "⌘⇧E", Disabled: !supported},
		{Key: "git", Label: i18n.Text("sidebar.openGit"), Icon: lucide.GitBranch, Shortcut: "⌘⇧G", Disabled: !supported},
	}
	if w.remoteToolsAvailable() {
		items = append(items, ui.MenuItem{Key: "remote-files", Label: i18n.Text("sidebar.openRemoteFiles"), Icon: lucide.Folder, Children: w.sshMenuItems("sftp:")})
	}
	if w.supportsSSH() {
		items = append(items, ui.MenuItem{Key: "ssh", Label: i18n.Text("sidebar.connectSSHHost"), Icon: lucide.Server, Children: w.sshMenuItems("ssh-tab:")})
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
	if active := session.TabForPane(pane); active != nil && len(active.Panes) == 1 {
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
	session := w.state.Session(w.view.session)
	if session == nil {
		return
	}
	fallback := ""
	if w.view.pane == pane {
		for _, entry := range w.conversationEntries(*session) {
			for _, child := range entry.children {
				if child.pane != nil && child.pane.ID == pane && child.group != nil {
					fallback = child.group.chat.ID
				}
			}
		}
	}
	w.call(ipc.Control{Op: "closePane", SessionID: session.ID, PaneID: pane, NodeID: fallback}, func(result ipc.Result) {
		w.focusPending = true
		if result.TabID != "" && w.view.session == session.ID {
			w.activateTabLocally(result.TabID)
		}
	})
}
