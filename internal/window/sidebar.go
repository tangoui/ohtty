package window

import (
	"cmp"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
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
	test := w.attention.Latest[model.HookTestKey("")]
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
	w.sidebarContext = nil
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
			if len(w.state.Sessions) == 0 && len(w.state.Groups) == 0 && !test.Unread {
				w.sidebarEmpty(c)
			}
			if len(attention) > 0 || test.Unread {
				unread := len(w.attention.Unread())
				if unread == 0 {
					unread = len(attention)
				}
				sidebarSection(c, prefs.cardsFor("attention"), prefs, true, func() {
					var heading *ui.Box
					ui.Row(c, func() {
						var action ui.Interaction
						ui.Tooltip(c, i18n.Text("sidebar.attentionHint"), func() {
							heading, action = captionRow(c, i18n.Text("sidebar.attentionCount", "count", unread),
								i18n.Text("sidebar.attentionDescription", "count", unread), lucide.Bell, text.Semibold, c.Theme.Error.Base)
						}).Style(layout.Grow(1), layout.MinW(0))
						if action.Clicked {
							w.toggleGroup("attention")
						}
						if captionButton(c, i18n.Text("sidebar.readAllAttention"), i18n.Text("sidebar.readAllAttention"), nil, text.Regular, c.Theme.TextSecondary) {
							w.readAllSidebarAttention(attention)
						}
					}, layout.Middle(), layout.Gap(4))
					w.sidebarContextFor(c, heading.ID(), func() ([]ui.MenuItem, func(string)) {
						label := i18n.Text("sidebar.collapseAttention")
						if w.collapsedGroups["attention"] {
							label = i18n.Text("sidebar.expandAttention")
						}
						return []ui.MenuItem{{Key: "fold", Label: label}, {Key: "read", Label: i18n.Text("sidebar.readAllAttention"), Icon: lucide.Check}},
							func(key string) {
								if key == "read" {
									w.readAllSidebarAttention(attention)
								} else {
									w.toggleGroup("attention")
								}
							}
					})
					if !w.collapsedGroups["attention"] {
						if test.Unread {
							if ui.Button(c, test.SummaryFor(i18n.Current())).Text().Small().Icon(lucide.Bell).Clicked() {
								w.acknowledgeHookTest(test)
							}
						}
						for _, s := range attention {
							remember(s, "attention")
						}
					}
				})
			}
			ordered := slices.Clone(w.state.Groups)
			if totals[model.Ungrouped] != 0 {
				ordered = append(ordered, model.Group{ID: model.Ungrouped, Name: i18n.Text("sidebar.ungrouped")})
			}
			for i, group := range ordered {
				if i != 0 || len(attention) != 0 || test.Unread {
					gap := float32(12)
					if prefs.Compact {
						gap = 8
					}
					ui.Row(c, func() {}, layout.H(gap)).A11yHidden()
				}
				sidebarSection(c, prefs.cardsFor(group.ID), prefs, false, func() {
					w.sidebarGroup(c, group, totals[group.ID], unreadByGroup[group.ID])
					if !group.Collapsed {
						w.drawSidebarHostRows(c, group.ID, groups[group.ID], remember)
					}
				})
			}
		}, layout.Fill(), layout.MinH(0))
		if w.client != nil {
			if point, ok := c.ContextMenuFor(scroll.ID()); ok {
				if w.sidebarContext != nil {
					w.sidebarContext()
				} else {
					contextMenuAt(c, scroll.ID(), point, []ui.MenuItem{{Key: "create", Label: i18n.Text("sidebar.newGroup"), Icon: lucide.FolderPlus}},
						func(string) { w.groupCreateOpen, w.groupCreateFor = true, "" })
				}
			}
		}
		w.sidebarContext = nil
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
		w.permissionHint(c)
		w.updateHint(c, false)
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
		ui.Text(c, i18n.Text("sidebar.noSessions")).Size(13).Secondary()
		if ui.Button(c, i18n.Text("sidebar.newSession")).Size(ui.Small).Disabled(w.client == nil || w.busy).Clicked() {
			w.openCreate()
		}
	}, layout.H(116), layout.Center(), layout.Gap(8))
}

func (w *Window) sidebarHeader(c *ui.Context) {
	ui.Row(c, func() {
		if w.manager != nil && systemTrafficLights() {
			ui.Row(c, func() {}, layout.W(66), layout.Shrink(0))
		}
		var brand func()
		if drawsWindowControls(c) {
			brand = func() { appBrand(c, w.sidebarPixels() >= 240, 14) }
		}
		titleDragAreaWith(c, workspaceTitleHeight-titleControlBottomInset(), brand)
		size := float32(24)
		if w.sidebarPixels() < 220 {
			size = 18
		}
		w.sidebarSearchButton(c, size)
		newSession := i18n.Text("sidebar.newSessionWithPlus")
		sidebarTitleButton(c, size, lucide.Plus, newSession, newSession, w.client == nil || w.busy, w.openCreate)
		w.sidebarCreateMenu(c, size)
		notifications := i18n.Text("sidebar.notificationCenter")
		sidebarTitleButton(c, size, lucide.Bell, notifications, notifications, false, func() { w.paletteAttention, w.paletteOpen = true, true })
		collapse := i18n.Text("sidebar.collapseSidebar")
		sidebarTitleButton(c, size, lucide.PanelLeftClose, collapse, collapse, false, w.toggleSidebar)
	}, layout.H(workspaceTitleHeight), layout.Middle(), layout.Gap(2),
		layout.Padding(geom.Insets{Bottom: titleControlBottomInset()}),
		// Cancel the sidebar column gap so the first sidebar card starts at the
		// same height as the content card beside the tab bar.
		layout.Margin(geom.Insets{Bottom: -sidebarColumnGap}))
}

// sidebarColumnGap is the gap between the sidebar header and its list.
const sidebarColumnGap = 4

func sidebarTitleButton(c *ui.Context, size float32, glyph *icon.Icon, label, tip string, disabled bool, action func()) {
	ui.Tooltip(c, tip, func() {
		ui.Disabled(c, disabled, func() {
			if ui.IconButton(c, glyph, label).Size(size, 14).Clicked() {
				action()
			}
		})
	})
}

func (w *Window) sidebarSearchButton(c *ui.Context, size float32) {
	shortcut := "⌘K"
	if runtime.GOOS != "darwin" {
		shortcut = "Ctrl+K"
	}
	sidebarTitleButton(c, size, lucide.Search, i18n.Text("sidebar.commandPalette"),
		i18n.Text("sidebar.searchShortcut", "shortcut", shortcut), false, w.openSidebarSearch)
}

func (w *Window) openSidebarSearch() {
	w.paletteAttention, w.paletteOpen = false, true
}

func hostLabel(host string) string {
	if host == "" || host == "local" {
		return i18n.Text("sidebar.local")
	}
	return host
}

func (w *Window) compactSidebar(c *ui.Context) {
	attention, regular := w.compactSessionGroups()
	ui.Column(c, func() {
		if w.manager != nil && systemTrafficLights() {
			ui.Row(c, func() {}, layout.H(workspaceTitleHeight+4))
		} else if drawsWindowControls(c) {
			// The collapsed sidebar keeps the app's icon, centered in its
			// 36-point column, in a row level with the tab bar.
			ui.Row(c, func() {
				titleDragAreaWith(c, workspaceTitleHeight, func() { appBrand(c, false, 8) })
			}, layout.H(workspaceTitleHeight), layout.Margin(geom.Insets{Bottom: 4}))
		}
		ui.Scroll(c, func() {
			if test := w.attention.Latest[model.HookTestKey("")]; test.Unread {
				label := test.SummaryFor(i18n.Current())
				sidebarTitleButton(c, 28, lucide.Bell, label, label, false, func() { w.acknowledgeHookTest(test) })
			}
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
		w.updateHint(c, true)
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
				if row.kind == "session" && row.rect.H != sidebarSessionHeight {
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
					w.openSidebarSession(session.ID)
				}
				if w.client != nil {
					if point, ok := c.ContextMenuFor(box.ID()); ok {
						contextMenuAt(c, box.ID(), point, w.sessionActions(session), func(key string) {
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

func (w *Window) openSidebarSession(session string) {
	w.showSession(session)
	if test := w.attention.Latest[model.HookTestKey(session)]; test.Unread {
		w.acknowledgeHookTest(test)
	}
}

func (w *Window) acknowledgeHookTest(test model.AttentionEvent) {
	w.call(ipc.Control{Op: "attentionRead", PaneID: test.AttentionKey(), Sequence: test.Sequence}, nil)
}

func (w *Window) sessionRow(c *ui.Context, s model.Session, group string, prefs sidebarPreferences) geom.Rect {
	var rect geom.Rect
	ui.Key(c, group+"/"+s.ID, func() {
		entries := w.conversationEntries(s)
		state := w.sessionAppearance(s)
		title := w.sessionTitle(s)
		meta, full, _ := w.sidebarMetadata(s, state, c.Now())
		identity := w.sidebarIdentity(s)
		height := float32(sidebarSessionHeight)
		titleSize := float32(13)
		if prefs.Compact {
			titleSize = 12
		}
		selected := w.view.session == s.ID
		ui.Tooltip(c, title+" · "+full, func() {
			row := ui.Div(c, layout.H(height), layout.PadVH(0, 8))
			row.Semantics(a11y.RoleButton, title).A11y(func(node *a11y.Node) { node.Description = full })
			action := row.Focusable(input.CursorPointer)
			rect = row.Rect()
			w.trackSidebarDrag(c, row, action, sidebarDropTarget{id: s.ID, group: group, kind: "session"})
			row.Body(func() {
				ui.Row(c, func() {
					switch {
					case identity.brand != "":
						agentBadge(c, identity.brand, workspaceAgentIconSize)
					case len(s.Tabs) == 0 || s.Tabs[0].IsTerminal():
						w.terminalStatusDot(c, state, w.sessionSSHHost(s))
					default:
						ui.Icon(c, identity.glyph).Size(workspaceAgentIconSize).Color(c.Theme.TextSecondary)
					}
					switch {
					case w.renameID == s.ID:
						w.renameInput(c, s)
					case w.dirEditID == s.ID:
						w.sessionDirectoryInput(c, s)
					default:
						ui.Text(c, title).Size(titleSize).Weight(text.Weight(560)).NoWrap().Ellipsis().
							Layout(layout.Grow(1), layout.MinW(0))
						if _, active := w.aiActivity("", s.ID); active {
							ui.Text(c, "AI").Size(11).Color(aiActivityColor(c.Theme.Dark)).NoWrap()
						}
						if w.attention.Latest[model.HookTestKey(s.ID)].Unread {
							ui.Tag(c, i18n.Text("hooks.testBadge")).Color("secondary").Size(ui.Small)
						}
						if meta != "" {
							ui.Text(c, meta).Size(11).Color(c.Theme.TextTertiary).NoWrap().Layout(layout.Shrink(0))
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
				}, layout.H(height), layout.Middle(), layout.Gap(8))
			})
			w.sidebarContextFor(c, row.ID(), func() ([]ui.MenuItem, func(string)) {
				return w.sessionActions(s), func(key string) { w.sessionAction(s, key) }
			})
			if selected {
				row.A11yState(a11y.Selected)
			}
			if selected && !w.sessionExpanded(s.ID) {
				styleSelectedSidebarRow(c, row)
			} else if action.Hovered {
				row.Bg(c.Theme.ItemHoverBg)
			}
			row.Radius(7)
			if action.FocusVisible {
				row.Border(1, c.Theme.FocusRing)
			}
			if action.Clicked && !w.sidebarDrag.moving {
				if action.Clicks == 2 && w.client != nil {
					w.sessionAction(s, "rename")
				} else {
					w.openSidebarSession(s.ID)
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
			ui.Column(c, func() {
				for _, entry := range entries {
					w.sidebarTabRow(c, s, entry, titles[entry.id], prefs)
				}
			}, layout.Stretch(), layout.MinW(0))
		}
	})
	return rect
}

func sidebarHasChildren(s model.Session) bool {
	return len(s.Tabs) != 0
}

func (w *Window) sidebarTreeToggle(c *ui.Context, s model.Session, title string, count int) {
	label, glyph := i18n.Text("sidebar.expandNamed", "name", title), lucide.ChevronRight
	if w.sessionExpanded(s.ID) {
		label, glyph = i18n.Text("sidebar.collapseNamed", "name", title), lucide.ChevronDown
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

func sidebarChildRow(c *ui.Context, title, name string, prefs sidebarPreferences, selected bool, leading, trailing func()) (*ui.Box, ui.Interaction) {
	font := float32(12)
	if prefs.Compact {
		font = 11
	}
	row := ui.Row(c, func() {
		ui.Row(c, leading, layout.Size(workspaceAgentIconSize, workspaceAgentIconSize),
			layout.Center(), layout.Shrink(0)).A11yHidden()
		label := ui.Text(c, title).Size(font).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		if selected {
			label.Weight(text.Medium)
		} else {
			label.Secondary()
		}
		ui.Row(c, trailing, layout.Middle(), layout.Gap(8), layout.Shrink(0))
	}, layout.H(sidebarChildHeight), layout.Stretch(), layout.PadVH(0, 8), layout.Gap(8), layout.Middle()).
		Semantics(a11y.RoleButton, name).Radius(7)
	action := row.Focusable(input.CursorPointer)
	if selected {
		row.Bg(activeTabBackground(c.Theme)).Border(1, c.Theme.BorderSecondary).A11yState(a11y.Selected)
	} else if action.Hovered {
		row.Bg(c.Theme.ItemHoverBg)
	}
	if action.FocusVisible {
		row.Border(1, c.Theme.FocusRing)
	}
	return row, action
}

func (w *Window) sidebarTabRow(c *ui.Context, session model.Session, entry conversationTab, title string, prefs sidebarPreferences) {
	tab := entry.tab
	ui.Key(c, entry.id, func() {
		state := w.conversationStatus(entry)
		selected := w.view.session == session.ID && w.view.tab == tab.ID && (entry.pane == nil || w.view.pane == entry.pane.ID)
		if selected && entry.agentSplit {
			selected = !slices.ContainsFunc(entry.children, func(child conversationTab) bool { return child.group != nil && child.pane.ID == w.view.pane })
		}
		menuAction := false
		brand := w.tabVisualAgent(session, entry)
		row, action := sidebarChildRow(c, title, i18n.Text("sidebar.namedTab", "name", title), prefs, selected, func() {
			w.workspaceTabIcon(c, entry, brand, state)
		}, func() {
			if !entry.agentSplit {
				sidebarStatusMarker(c, state)
			}
			if entry.group != nil && !entry.agentSplit {
				menuAction = w.sidebarConversationMenu(c, session, entry, title, selected)
			} else if brand != "" && !entry.agentSplit {
				sidebarModeMarker(c, tab.Kind == model.ChatTab, selected)
			} else if tab.Kind == model.SSHTab && w.remoteToolsAvailable() {
				menuAction = w.sshFileMenu(c, session, tab, title, false)
			}
		})
		if state.projectBadge() || tab.IsTerminal() || brand != "" {
			row.A11y(func(node *a11y.Node) {
				node.Description = state.label
				if brand != "" && !entry.agentSplit {
					node.Description = entry.shape() + " · " + state.label
				}
			})
		}
		w.sidebarContextFor(c, row.ID(), func() ([]ui.MenuItem, func(string)) {
			return w.sidebarTabMenu(session, entry, title)
		})
		if action.Clicked && !menuAction {
			w.selectConversationEntry(session.ID, entry)
		}
		if entry.split {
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
								label = i18n.Text("sidebar.namedPane", "name", i+1)
							}
							w.sidebarPane(c, session, *child.pane, label, prefs)
						}
					}
				}, layout.Grow(1), layout.MinW(0))
			}, layout.Margin(geom.Insets{Left: 12}), layout.Gap(3), layout.Stretch())
		}
	})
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
		title = i18n.Text("sidebar.terminal")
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
	ui.Key(c, pane.ID, func() {
		state := w.appearance(pane)
		selected := w.view.session == s.ID && w.view.pane == pane.ID
		brand := pane.BrandAgent()
		row, action := sidebarChildRow(c, title, i18n.Text("sidebar.namedPane", "name", title), prefs, selected, func() {
			if brand != "" {
				agentBadge(c, brand, workspaceAgentIconSize)
			} else {
				hostID := ""
				if tab := s.TabForPane(pane.ID); tab != nil {
					hostID = tab.HostID
				}
				w.terminalStatusDot(c, state, hostID)
			}
		}, func() {
			sidebarStatusMarker(c, state)
			if brand != "" {
				sidebarModeMarker(c, false, selected)
			}
		})
		row.A11y(func(n *a11y.Node) { n.Description = s.Name + " · " + state.label })
		w.sidebarContextFor(c, row.ID(), func() ([]ui.MenuItem, func(string)) {
			return w.sidebarPaneMenu(s, pane)
		})
		if action.Clicked {
			w.showSession(s.ID)
			w.showPane(pane.ID)
		}
	})
}

func captionButton(c *ui.Context, title, name string, glyph *icon.Icon, weight text.Weight, color theme.Color) bool {
	_, interaction := captionRow(c, title, name, glyph, weight, color)
	return interaction.Clicked
}

func captionRow(c *ui.Context, title, name string, glyph *icon.Icon, weight text.Weight, color theme.Color) (*ui.Box, ui.Interaction) {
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
	return box, interaction
}

func sublabel(path, command string) string {
	label := i18n.Text("sidebar.localPath", "path", path)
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
