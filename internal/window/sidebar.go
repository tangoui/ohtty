package window

import (
	"cmp"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/model"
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

func (w *Window) sidebar(c *ui.Context) {
	attention, regular := w.compactSessionGroups()
	prefs := w.sidebarPreferences()
	groups := make(map[string][]model.Session)
	totals, unreadByGroup := make(map[string]int), make(map[string]int)
	groupID := func(session model.Session) string {
		if session.GroupID == "" {
			return model.Ungrouped
		}
		return session.GroupID
	}
	for _, session := range w.state.Sessions {
		totals[groupID(session)]++
	}
	for _, session := range attention {
		unreadByGroup[groupID(session)]++
	}
	for _, session := range regular {
		id := groupID(session)
		groups[id] = append(groups[id], session)
	}
	w.sidebarTargets = w.sidebarTargets[:0]
	ui.Column(c, func() {
		w.sidebarHeader(c)
		var located geom.Rect
		remember := func(s model.Session, group string) {
			rect := w.sessionRow(c, s, group, prefs)
			if s.ID == w.locateSession {
				located = rect
			}
		}
		scroll := ui.Scroll(c, func() {
			if len(w.state.Sessions) == 0 && len(w.state.Groups) == 0 {
				w.sidebarEmpty(c)
			}
			if len(attention) > 0 {
				unread := len(w.attention.Unread())
				if unread == 0 {
					unread = len(attention)
				}
				sidebarSection(c, prefs.cardsFor("attention"), prefs, true, func() {
					if captionButton(c, fmt.Sprintf("需要处理  %d", unread), fmt.Sprintf("需要处理 · %d", unread), lucide.Bell, text.Semibold, c.Theme.Error.Base) {
						w.toggleGroup("attention")
					}
					if !w.collapsedGroups["attention"] {
						for _, s := range attention {
							remember(s, "attention")
						}
					}
				})
			}
			ordered := slices.Clone(w.state.Groups)
			if totals[model.Ungrouped] != 0 {
				ordered = append(ordered, model.Group{ID: model.Ungrouped, Name: "未分组"})
			}
			for i, group := range ordered {
				if i != 0 || len(attention) != 0 {
					gap := float32(12)
					if prefs.Compact {
						gap = 8
					}
					ui.Row(c, func() {}, layout.H(gap)).A11yHidden()
				}
				sidebarSection(c, prefs.cardsFor(group.ID), prefs, false, func() {
					w.sidebarGroup(c, group, totals[group.ID], unreadByGroup[group.ID], prefs)
					if !group.Collapsed {
						w.drawSidebarHostRows(c, group.ID, groups[group.ID], remember)
					}
				})
			}
		}, layout.Fill(), layout.MinH(0))
		if w.client != nil {
			if point, ok := c.ContextMenuFor(scroll.ID()); ok {
				if !slices.ContainsFunc(w.sidebarTargets, func(row sidebarDropTarget) bool { return row.rect.Contains(point) }) {
					ui.ContextMenuAt(c, scroll.ID(), point, []ui.MenuItem{{Key: "create", Label: "新建分组", Icon: lucide.FolderPlus}},
						func(string) { w.groupCreateOpen, w.groupCreateFor = true, "" })
				}
			}
		}
		w.finishSidebarDrag(c)
		w.keepSidebarPosition(c, scroll, prefs)
		if w.locateSession != "" && located.H > 0 && scroll.Rect().H > 0 {
			view := scroll.Rect()
			_, offset := scroll.PaintedOffset()
			if located.Y < view.Y || located.Y+located.H > view.Y+view.H {
				scroll.ScrollTo(0, offset+float64(located.Y-view.Y))
			}
			w.locateSession = ""
		}
		ui.Row(c, func() {
			w.settingsMenu(c)
			ui.Row(c, func() {}, layout.Grow(1))
			w.serviceIndicator(c)
		}, layout.Middle())
	}, layout.Fill(), layout.Padding(geom.Insets{Left: 8, Right: 5, Bottom: 8}), layout.Gap(sidebarColumnGap))
}

func sidebarSection(c *ui.Context, cards bool, prefs sidebarPreferences, attention bool, body func()) {
	gap := float32(1)
	if cards {
		gap = 3
	}
	if prefs.Compact {
		gap--
	}
	var section *ui.Box
	if cards {
		background := theme.Mix(c.Theme.BgLayout, c.Theme.BgContainer, .50)
		if attention {
			background = theme.Mix(background, c.Theme.Error.Base, .06)
		}
		section = ui.Div(c, layout.Gap(gap), layout.PadVH(3, 4)).Bg(background).Border(1, c.Theme.BorderSecondary).Radius(8)
	} else {
		section = ui.Div(c, layout.Gap(gap))
	}
	section.Body(body)
}

func (w *Window) sidebarEmpty(c *ui.Context) {
	ui.Column(c, func() {
		ui.Icon(c, lucide.Terminal).Size(20).Color(c.Theme.TextSecondary)
		ui.Text(c, "还没有会话").Size(13).Secondary()
		if ui.Button(c, "新建会话").Size(ui.Small).Disabled(w.client == nil || w.busy).Clicked() {
			w.openCreate()
		}
	}, layout.H(116), layout.Center(), layout.Gap(8))
}

func (w *Window) sidebarHeader(c *ui.Context) {
	ui.Row(c, func() {
		if w.manager != nil && windowAppearance().TitleBar != 0 {
			ui.Row(c, func() {}, layout.W(66), layout.Shrink(0))
		}
		ui.Row(c, func() {}, layout.Fill())
		w.sidebarSearchButton(c)
		sidebarTitleButton(c, lucide.Plus, "＋ 新建会话", "＋ 新建会话", w.client == nil || w.busy, w.openCreate)
		w.sidebarCreateMenu(c)
		sidebarTitleButton(c, lucide.Bell, "提醒中心", "提醒中心", false, func() { w.paletteAttention, w.paletteOpen = true, true })
		sidebarTitleButton(c, lucide.PanelLeftClose, "折叠侧栏", "折叠侧栏", false, w.toggleSidebar)
	}, layout.H(workspaceTitleHeight), layout.Middle(), layout.Gap(2),
		layout.Padding(geom.Insets{Bottom: titleControlBottomInset()}),
		// Cancel the sidebar column gap so the first sidebar card starts at the
		// same height as the content card beside the tab bar.
		layout.Margin(geom.Insets{Bottom: -sidebarColumnGap}))
}

// sidebarColumnGap is the gap between the sidebar header and its list.
const sidebarColumnGap = 4

func sidebarTitleButton(c *ui.Context, glyph *icon.Icon, label, tip string, disabled bool, action func()) {
	ui.Tooltip(c, tip, func() {
		ui.Disabled(c, disabled, func() {
			if ui.IconButton(c, glyph, label).Size(24, 14).Clicked() {
				action()
			}
		})
	})
}

func (w *Window) sidebarSearchButton(c *ui.Context) {
	shortcut := "⌘K"
	if runtime.GOOS != "darwin" {
		shortcut = "Ctrl+K"
	}
	sidebarTitleButton(c, lucide.Search, "命令面板", "搜索 / 命令面板 "+shortcut, false, w.openSidebarSearch)
}

func (w *Window) openSidebarSearch() {
	w.paletteAttention, w.paletteOpen = false, true
}

func hostLabel(host string) string {
	if host == "" || host == "local" {
		return "本机"
	}
	return host
}

func (w *Window) compactSidebar(c *ui.Context) {
	attention, regular := w.compactSessionGroups()
	ui.Column(c, func() {
		if w.manager != nil && windowAppearance().TitleBar != 0 {
			ui.Row(c, func() {}, layout.H(workspaceTitleHeight+4))
		}
		ui.Scroll(c, func() {
			for _, session := range attention {
				w.compactSession(c, session)
			}
			if len(attention) != 0 && len(regular) != 0 {
				ui.Row(c, func() {
					ui.Row(c, func() {}, layout.Size(20, 1)).Bg(c.Theme.BorderSecondary)
				}, layout.Size(36, 8), layout.Center())
			}
			groupOrder := make(map[string]int, len(w.state.Groups))
			for _, group := range w.state.Groups {
				groupOrder[group.ID] = group.Order
			}
			slices.SortStableFunc(regular, func(a, b model.Session) int { return cmp.Compare(groupOrder[a.GroupID], groupOrder[b.GroupID]) })
			for i, session := range regular {
				if i > 0 && regular[i-1].GroupID != session.GroupID {
					ui.Row(c, func() {
						ui.Row(c, func() {}, layout.Size(20, 1)).Bg(c.Theme.BorderSecondary)
					}, layout.Size(36, 5), layout.Center())
				}
				w.compactSession(c, session)
			}
		}, layout.Fill(), layout.MinH(0), layout.Gap(5))
		ui.Row(c, func() {
			ui.ConfigProvider(c).Defaults("Tooltip", ui.Props{"placement": "right"}).Body(func() { w.serviceIndicator(c) })
		}, layout.H(24), layout.Center())
		ui.Row(c, func() { w.settingsMenu(c) }, layout.H(28), layout.Center())
	}, layout.Fill(), layout.Padding(geom.Insets{Left: 4, Right: 4, Bottom: 8}), layout.Gap(4))
}

func (w *Window) compactSessionGroups() (attention, regular []model.Session) {
	for _, session := range w.state.Sessions {
		if w.sessionAppearance(session).attention {
			attention = append(attention, session)
		} else {
			regular = append(regular, session)
		}
	}
	slices.SortStableFunc(attention, func(a, b model.Session) int {
		if priority := cmp.Compare(w.sessionAppearance(b).priority, w.sessionAppearance(a).priority); priority != 0 {
			return priority
		}
		return cmp.Compare(w.attentionTime(b), w.attentionTime(a))
	})
	return attention, regular
}

type sidebarAnchor struct {
	id, group string
	delta     float32
}

func (w *Window) keepSidebarPosition(c *ui.Context, scroll *ui.ScrollBox, prefs sidebarPreferences) {
	if w.sidebarRendered != prefs {
		w.sidebarRendered = prefs
		if w.sidebarTop.id != "" {
			w.sidebarRestore = 2
		}
	}
	if w.sidebarRestore > 0 {
		// A commit and the paint that follows it still use the previous bounds.
		w.sidebarRestore--
		c.Invalidate()
		return
	}
	viewport := scroll.Rect()
	_, offset := scroll.PaintedOffset()
	if w.sidebarRenderedAnchor != prefs {
		for _, row := range w.sidebarTargets {
			if row.id == w.sidebarTop.id && row.group == w.sidebarTop.group && row.rect.H > 0 {
				if row.kind == "session" && row.rect.H != prefs.rowHeight(row.group) {
					c.Invalidate()
					return
				}
				w.sidebarRenderedAnchor = prefs
				delta := min(w.sidebarTop.delta, row.rect.H-1)
				scroll.ScrollTo(0, offset+float64(row.rect.Y+delta-viewport.Y))
				return
			}
		}
		w.sidebarRenderedAnchor = prefs
	}
	w.sidebarTop = sidebarAnchor{}
	if offset == 0 {
		return
	}
	for _, row := range w.sidebarTargets {
		if row.rect.H > 0 && row.rect.Bottom() > viewport.Y && row.rect.Y < viewport.Bottom() {
			w.sidebarTop = sidebarAnchor{row.id, row.group, viewport.Y - row.rect.Y}
			return
		}
	}
}

func (w *Window) compactSession(c *ui.Context, session model.Session) {
	title := w.sessionTitle(session)
	status := w.sessionAppearance(session)
	_, full, _ := w.sidebarMetadata(session, status, time.Now())
	identity := w.sidebarIdentity(session)
	hostColor, hasHostColor := sshHostColor(w.state.SSHHost(w.sessionSSHHost(session)))
	size := float32(28)
	if w.sidebarPreferences().Compact {
		size = 24
	}
	ui.Key(c, session.ID, func() {
		ui.Row(c, func() {
			ui.Tooltip(c, title+" · "+full, func() {
				box := ui.Row(c, func() {
					identity.drawIcon(c)
				}, layout.Size(size, size), layout.Center()).
					Semantics(a11y.RoleButton, title).Radius(7).Bg(c.Theme.FillSecondary).
					A11y(func(n *a11y.Node) { n.Description = full })
				if session.ID == w.view.session {
					box.Bg(c.Theme.ItemSelectedBg).Border(1, c.Theme.BorderSecondary).A11yState(a11y.Selected)
				}
				if hasHostColor || status.projectBadge() || status.tag == "processing" {
					box.PaintOver(func(l *paint.List, r geom.Rect) {
						if hasHostColor {
							l.Fill(geom.R(r.X+2, r.Y+2, 6, 6), geom.Rad(3), hostColor)
						}
						if status.projectBadge() || status.tag == "processing" {
							status.drawMarker(l, avatarBadge(r), status.color(c.Theme))
						}
					})
				}
				if box.Focusable(input.CursorPointer).Clicked {
					w.showSession(session.ID)
				}
				if w.client != nil {
					if point, ok := c.ContextMenuFor(box.ID()); ok {
						ui.ContextMenuAt(c, box.ID(), point, w.sessionActions(session), func(key string) {
							w.sessionAction(session, key)
						})
					}
				}
			}).Placement("right").Arrow(true).Content(func() {
				ui.Column(c, func() {
					ui.Text(c, title).Weight(text.Medium)
					ui.Text(c, full).Size(c.Theme.FontSizeSM).Secondary()
				}, layout.MaxW(310), layout.Gap(3))
			})
		}, layout.Size(36, size), layout.Center())
	})
}

func avatarBadge(tile geom.Rect) geom.Rect {
	return geom.R(tile.Right()-11, tile.Y+3, 8, 8)
}

func (w *Window) sessionRow(c *ui.Context, s model.Session, group string, prefs sidebarPreferences) geom.Rect {
	var rect geom.Rect
	ui.Key(c, group+"/"+s.ID, func() {
		entries := w.conversationEntries(s)
		state := w.sessionAppearance(s)
		title := w.sessionTitle(s)
		meta, full, _ := w.sidebarMetadata(s, state, c.Now())
		identity := w.sidebarIdentity(s)
		cards := prefs.cardsFor(group)
		height := prefs.rowHeight(group)
		tileSize, titleSize, metaSize := float32(21), float32(13), float32(11)
		if cards {
			tileSize = 28
		}
		if prefs.Compact {
			tileSize, titleSize, metaSize = 18, 12, 10
			if cards {
				tileSize = 24
			}
		}
		selected := w.view.session == s.ID
		weight := text.Medium
		if selected {
			weight = text.Semibold
		}
		ui.Tooltip(c, title+" · "+full, func() {
			row := ui.Div(c, layout.H(height), layout.PadVH(0, 5))
			row.Semantics(a11y.RoleButton, title).A11y(func(node *a11y.Node) { node.Description = full })
			action := row.Focusable(input.CursorPointer)
			rect = row.Rect()
			w.trackSidebarDrag(c, row, action, sidebarDropTarget{id: s.ID, group: group, kind: "session"})
			row.Body(func() {
				ui.Row(c, func() {
					tile := ui.Row(c, func() {
						identity.drawIcon(c)
					}, layout.Size(tileSize, tileSize), layout.Center(), layout.Shrink(0))
					if cards {
						tile.Bg(theme.Mix(c.Theme.BgContainer, identity.color(c.Theme), .12)).Radius(6)
					}
					if color, ok := sshHostColor(w.state.SSHHost(w.sessionSSHHost(s))); ok {
						tile.PaintOver(func(list *paint.List, rect geom.Rect) {
							list.Fill(geom.R(rect.X, rect.Y, 5, 5), geom.Rad(3), color)
						})
					}
					switch {
					case w.renameID == s.ID:
						w.renameInput(c, s)
					case w.dirEditID == s.ID:
						w.sessionDirectoryInput(c, s)
					default:
						content := func() {
							ui.Text(c, title).Size(titleSize).Weight(weight).NoWrap().Ellipsis().Layout(layout.MinW(0))
							if meta != "" {
								ui.Text(c, meta).Size(metaSize).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0))
							}
						}
						if cards {
							ui.Column(c, content, layout.Grow(1), layout.MinW(0))
						} else {
							ui.Row(c, content, layout.Grow(1), layout.MinW(0), layout.Middle(), layout.Gap(6))
						}
					}
					ui.Row(c, func() {
						if w.client != nil && sshSessionTab(s) != nil {
							w.sessionMenuButton(c, s)
						}
						if sidebarHasChildren(s) {
							w.sidebarTreeToggle(c, s, title, len(entries))
						}
					}, layout.Shrink(0), layout.Middle())
				}, layout.H(height), layout.Middle(), layout.Gap(6))
			})
			if w.client != nil {
				if point, ok := c.ContextMenuFor(row.ID()); ok {
					ui.ContextMenuAt(c, row.ID(), point, w.sessionActions(s), func(key string) { w.sessionAction(s, key) })
				}
			}
			if selected {
				row.A11yState(a11y.Selected)
			}
			if action.Hovered {
				row.Bg(c.Theme.ItemHoverBg)
			}
			row.Radius(6)
			if action.FocusVisible {
				row.Border(1, c.Theme.FocusRing)
			}
			if action.Clicked && !w.sidebarDrag.moving {
				if action.Clicks == 2 && w.client != nil {
					w.sessionAction(s, "rename")
				} else {
					w.showSession(s.ID)
				}
			}
			if sidebarHasChildren(s) {
				for _, key := range c.KeysFor(row.ID()) {
					if key.Down && (key.Key == input.KeyRight && !w.sessionExpanded(s.ID) || key.Key == input.KeyLeft && w.sessionExpanded(s.ID)) {
						w.toggleSessionTree(s.ID)
					}
				}
			}
		}).Placement("right").Style(layout.Stretch(), layout.MinW(0))
		if len(s.Tabs) != 0 && w.sessionExpanded(s.ID) {
			titles := w.visibleTabTitles(s, entries, true)
			// With the guide, gap, and tab padding, the tab icon starts
			// on the same vertical axis as the session title.
			ui.Row(c, func() {
				ui.Div(c, layout.W(1), layout.Stretch(), layout.Shrink(0)).Bg(c.Theme.BorderSecondary).A11yHidden()
				ui.Column(c, func() {
					for _, entry := range entries {
						w.sidebarTabRow(c, s, entry, titles[entry.id], prefs)
					}
				}, layout.Grow(1), layout.MinW(0))
			}, layout.Margin(geom.Insets{Left: tileSize - 1, Top: 2, Bottom: 3}), layout.Gap(4), layout.Stretch())
		}
	})
	return rect
}

func sidebarHasChildren(s model.Session) bool {
	return len(s.Tabs) != 0
}

func (w *Window) sidebarTreeToggle(c *ui.Context, s model.Session, title string, count int) {
	label, glyph := "展开 "+title, lucide.ChevronRight
	if w.sessionExpanded(s.ID) {
		label, glyph = "折叠 "+title, lucide.ChevronDown
	}
	button := ui.Row(c, func() {
		ui.Text(c, fmt.Sprint(count)).Size(10).Secondary().NoWrap()
		ui.Icon(c, glyph).Size(11).Color(c.Theme.TextSecondary)
	}, layout.H(24), layout.PadVH(0, 3), layout.Gap(3), layout.Middle(), layout.Shrink(0)).
		Semantics(a11y.RoleButton, label).A11yState(a11y.Expandable).Radius(c.Theme.RadiusSM)
	if w.sessionExpanded(s.ID) {
		button.A11yState(a11y.Expanded)
	}
	action := button.Focusable(input.CursorPointer)
	if action.Hovered {
		button.Bg(c.Theme.ItemHoverBg)
	}
	if action.Clicked {
		w.toggleSessionTree(s.ID)
	}
}

func (w *Window) sidebarTabRow(c *ui.Context, session model.Session, entry conversationTab, title string, prefs sidebarPreferences) {
	tab := entry.tab
	height, font := float32(25), float32(12)
	if prefs.Compact {
		height, font = 21, 11
	}
	ui.Key(c, entry.id, func() {
		state := w.conversationStatus(entry)
		selected := w.view.session == session.ID && w.view.tab == tab.ID && (entry.pane == nil || w.view.pane == entry.pane.ID)
		if selected && entry.agentSplit {
			selected = !slices.ContainsFunc(entry.children, func(child conversationTab) bool { return child.group != nil && child.pane.ID == w.view.pane })
		}
		menuAction := false
		row := ui.Row(c, func() {
			if entry.group != nil {
				agentBadge(c, entry.group.provider, 13)
			} else {
				w.sidebarTabIcon(c, session, tab)
			}
			w.sshHostDot(c, tab.HostID)
			label := ui.Text(c, title).Size(font).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
			if selected {
				label.Weight(text.Medium)
			}
			if state.projectBadge() && !entry.agentSplit {
				state.marker(c)
			}
			if entry.group != nil {
				menuAction = w.conversationMenu(c, session, entry, title, height-4)
			} else if tab.Kind == model.SSHTab && w.remoteToolsAvailable() {
				menuAction = w.sshFileMenu(c, session, tab, title, false)
			}
		}, layout.H(height), layout.PadVH(0, 6), layout.Gap(6), layout.Middle()).
			Semantics(a11y.RoleButton, "标签页 "+title).Radius(c.Theme.RadiusSM)
		if state.projectBadge() {
			row.A11y(func(node *a11y.Node) { node.Description = state.label })
		}
		action := row.Focusable(input.CursorPointer)
		if tab.Kind == model.SSHTab && w.remoteToolsAvailable() {
			if point, ok := c.ContextMenuFor(row.ID()); ok {
				ui.ContextMenuAt(c, row.ID(), point, []ui.MenuItem{remoteFilesEntry, {Key: "appearance", Label: "主机外观…"}}, func(key string) {
					if key == remoteFilesEntry.Key {
						w.openSSHTabFiles(session, tab, "")
					} else if key == "appearance" {
						w.openSSHAppearance(tab.HostID)
					}
				})
			}
		} else {
			w.sidebarHostContext(c, row.ID(), tab.HostID)
		}
		if selected {
			row.A11yState(a11y.Selected).Bg(c.Theme.ItemSelectedBg)
		} else if action.Hovered {
			row.Bg(c.Theme.ItemHoverBg)
		}
		if action.FocusVisible {
			row.Border(1, c.Theme.FocusRing)
		}
		if action.Clicked && !menuAction {
			w.selectConversationEntry(session.ID, entry)
		}
		if entry.split && !entry.agentSplit {
			titles := paneTitles(session, tab.Root)
			for _, child := range entry.children {
				w.sidebarPane(c, session, *child.pane, titles[child.pane.ID], prefs)
			}
		}
		if entry.agentSplit {
			titles := paneTitles(session, tab.Root)
			ui.Row(c, func() {
				ui.Div(c, layout.W(1), layout.Stretch(), layout.Shrink(0)).Bg(c.Theme.BorderSecondary).A11yHidden()
				ui.Column(c, func() {
					for i, child := range entry.children {
						if child.group != nil {
							w.sidebarTabRow(c, session, child, w.conversationTitle(session, child), prefs)
						} else {
							label := titles[child.pane.ID]
							if child.hiddenForm {
								label = "分屏 " + strconv.Itoa(i+1)
							}
							w.sidebarPane(c, session, *child.pane, label, prefs)
						}
					}
				}, layout.Grow(1), layout.MinW(0))
			}, layout.Margin(geom.Insets{Left: 11}), layout.Gap(3), layout.Stretch())
		}
	})
}

func (w *Window) sidebarTabIcon(c *ui.Context, session model.Session, tab model.Tab) {
	if id := w.tabBrandAgent(session, tab); id != "" {
		agentBadge(c, id, 13)
		return
	}
	ui.Icon(c, tabKindIcon(tab.Kind)).Size(13).Color(c.Theme.TextSecondary)
}

func paneTitles(s model.Session, root *model.Node) map[string]string {
	leaves := root.Leaves()
	titles := make(map[string]string, len(leaves))
	counts := make(map[string]int)
	for _, id := range leaves {
		pane := s.Pane(id)
		if pane == nil {
			continue
		}
		title := paneCaption(s, *pane)
		titles[id] = title
		counts[title]++
	}
	used := make(map[string]bool)
	for _, id := range leaves {
		title, ok := titles[id]
		if !ok || counts[title] < 2 {
			continue
		}
		var candidate string
		for n := 1; ; n++ {
			candidate = fmt.Sprintf("%s %d", title, n)
			if counts[candidate] == 0 && !used[candidate] {
				break
			}
		}
		titles[id] = candidate
		used[candidate] = true
	}
	return titles
}

func paneCaption(s model.Session, pane model.Pane) string {
	if pane.Name != "" {
		return pane.Name
	}
	title := pane.LastCommand
	if pane.Foreground != "" {
		title = pane.Foreground
	} else if pane.Command.Kind == model.Custom {
		if words := strings.Fields(title); len(words) != 0 {
			title = model.SafeSummary(filepath.Base(words[0]))
		}
	}
	if title == "" {
		title = "终端"
	}
	dir := pane.CurrentDir
	if !filepath.IsAbs(dir) || pane.CurrentDirRemote {
		dir = s.Dir
	}
	if filepath.IsAbs(dir) {
		title += " · " + homePathForPane(dir)
	}
	return title
}

func (w *Window) sidebarPane(c *ui.Context, s model.Session, pane model.Pane, title string, prefs sidebarPreferences) {
	height, font := float32(23), float32(12)
	if prefs.Compact {
		height, font = 19, 11
	}
	ui.Key(c, pane.ID, func() {
		state := w.appearance(pane)
		shortStatus := state.label
		if event := w.attention.Latest[pane.ID]; event.Reason == model.Done && event.Duration > 0 {
			shortStatus += " " + event.Duration.Round(time.Second).String()
		}
		row := ui.Row(c, func() {
			if id := pane.BrandAgent(); id != "" {
				agentBadge(c, id, 11)
			} else {
				ui.Icon(c, lucide.Terminal).Size(11).Color(c.Theme.TextSecondary)
			}
			ui.Text(c, title).Size(font).Secondary().NoWrap().Ellipsis().Layout(layout.Fill(), layout.MinW(0))
			if state.projectBadge() {
				state.marker(c)
			}
			if state.visiblePaneBadge() {
				ui.Text(c, shortStatus).Size(c.Theme.FontSizeSM).Secondary().NoWrap()
			}
		}, layout.H(height), layout.PadVH(0, 6), layout.Margin(geom.Insets{Left: 16}), layout.Gap(6), layout.Middle())
		row.Semantics(a11y.RoleButton, "分屏 "+title).A11y(func(n *a11y.Node) { n.Description = s.Name + " · " + state.label })
		interaction := row.Focusable(input.CursorPointer)
		if w.view.session == s.ID && w.view.pane == pane.ID {
			row.A11yState(a11y.Selected)
		} else if interaction.Hovered {
			row.Bg(c.Theme.ItemHoverBg)
		}
		row.Radius(c.Theme.RadiusSM)
		if interaction.FocusVisible {
			row.Border(1, c.Theme.FocusRing)
		}
		if interaction.Clicked {
			w.showSession(s.ID)
			w.showPane(pane.ID)
		}
	})
}

func captionButton(c *ui.Context, title, name string, glyph *icon.Icon, weight text.Weight, color theme.Color) bool {
	box := ui.Row(c, func() {
		if glyph != nil {
			ui.Icon(c, glyph).Size(12).Color(color)
		}
		ui.Text(c, title).Size(c.Theme.FontSizeSM).Weight(weight).Color(color).NoWrap().Ellipsis().Layout(layout.MinW(0))
	}, layout.H(23), layout.PadVH(0, 6), layout.Gap(5), layout.Middle(), layout.MinW(0)).
		Semantics(a11y.RoleButton, name).Radius(c.Theme.RadiusSM)
	interaction := box.Focusable(input.CursorPointer)
	if interaction.Hovered {
		box.Bg(c.Theme.ItemHoverBg)
	}
	if interaction.FocusVisible {
		box.Border(1, c.Theme.FocusRing)
	}
	return interaction.Clicked
}

func sublabel(path, command string) string {
	label := "本机 · " + path
	if command != "" {
		label += " · " + command
	}
	return label
}

func metadataStyle(c *ui.Context) text.Style {
	return text.Style{Size: c.Theme.FontSizeSM, FontFamily: c.Theme.FontFamily}
}

func middleText(c *ui.Context, value string, width float32) string {
	style := metadataStyle(c)
	fits := func(s string) bool { return text.Measure(s, style, text.Options{NoWrap: true}).W <= width }
	if fits(value) {
		return value
	}
	chars := []rune(value)
	lo, hi := 0, len(chars)
	for lo < hi {
		n := (lo + hi + 1) / 2
		candidate := string(chars[:n/2]) + "…" + string(chars[len(chars)-(n+1)/2:])
		if fits(candidate) {
			lo = n
		} else {
			hi = n - 1
		}
	}
	return string(chars[:lo/2]) + "…" + string(chars[len(chars)-(lo+1)/2:])
}
