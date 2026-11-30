package window

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

func (w *Window) sidebar(c *ui.Context) {
	groups := map[string][]model.Session{"local": nil}
	attention := make([]model.Session, 0)
	pattern := strings.ToLower(strings.TrimSpace(w.search))
	for _, session := range w.state.Sessions {
		if !strings.Contains(strings.ToLower(session.Name+" "+session.Dir), pattern) {
			continue
		}
		if w.sessionAppearance(session).attention {
			attention = append(attention, session)
		} else {
			host := session.HostID
			if host == "" {
				host = "local"
			}
			groups[host] = append(groups[host], session)
		}
	}
	slices.SortStableFunc(attention, func(a, b model.Session) int { return cmp.Compare(w.attentionTime(b), w.attentionTime(a)) })
	ui.Column(c, func() {
		w.sidebarHeader(c)
		search := ui.Input(c, &w.search).Placeholder("搜索会话").AllowClear().A11yLabel("搜索会话")
		_ = search.Changed()
		if w.searchFocus {
			search.Focus()
			w.searchFocus = false
		}
		var located geom.Rect
		remember := func(s model.Session, group string) {
			rect := w.sessionRow(c, s, group)
			if s.ID == w.locateSession {
				located = rect
			}
		}
		scroll := ui.Scroll(c, func() {
			if len(attention) > 0 {
				unread := len(w.attention.Unread())
				if unread == 0 {
					unread = len(attention)
				}
				w.groupHeader(c, "attention", fmt.Sprintf("需要处理 · %d", unread), len(attention), unread)
				if !w.collapsedGroups["attention"] {
					for _, s := range attention {
						remember(s, "attention")
					}
				}
			}
			hosts := []string{"local"}
			for host := range groups {
				if host != "local" {
					hosts = append(hosts, host)
				}
			}
			slices.Sort(hosts[1:])
			for _, host := range hosts {
				group := "host:" + host
				w.groupHeader(c, group, hostLabel(host), len(groups[host]), 0)
				if !w.collapsedGroups[group] {
					for _, session := range groups[host] {
						remember(session, group)
					}
				}
			}
		}, layout.Fill(), layout.MinH(0))
		if w.locateSession != "" && located.H > 0 && scroll.Rect().H > 0 {
			view := scroll.Rect()
			_, offset := scroll.PaintedOffset()
			if located.Y < view.Y || located.Y+located.H > view.Y+view.H {
				scroll.ScrollTo(0, offset+float64(located.Y-view.Y))
			}
			w.locateSession = ""
		}
		ui.Row(c, func() {
			toolButton(c, icon.Setting, "设置", w.client == nil, w.openSettings)
		})
	}, layout.Fill(), layout.Pad(10), layout.Gap(6)).Bg(c.Theme.BgLayout)
}

func (w *Window) sidebarHeader(c *ui.Context) {
	ui.Row(c, func() {
		if w.manager != nil && windowAppearance().TitleBar != 0 {
			ui.Row(c, func() {}, layout.W(66), layout.Shrink(0))
		}
		ui.Row(c, func() {}, layout.Fill())
		toolButton(c, icon.PanelLeft, "折叠侧栏", false, w.toggleSidebar)
		toolButton(c, icon.Plus, "＋ 新建会话", w.client == nil, w.openCreate)
	}, layout.H(25), layout.Middle(), layout.Gap(3))
}

func hostLabel(host string) string {
	if host == "" || host == "local" {
		return "本机"
	}
	return host
}

func (w *Window) groupHeader(c *ui.Context, key, title string, count, unread int) {
	collapsed := w.collapsedGroups[key]
	label := title
	if collapsed {
		label = fmt.Sprintf("%s · %d 会话 / %d 未读", title, count, unread)
	} else if unread == 0 {
		label = fmt.Sprintf("%s · %d", title, count)
	}
	arrow := icon.Down
	if collapsed {
		arrow = icon.Right
	}
	if ui.Button(c, label).Icon(arrow).Text().Small().Clicked() {
		w.toggleGroup(key)
	}
}

func (w *Window) compactSidebar(c *ui.Context) {
	ui.Column(c, func() {
		if w.manager != nil && windowAppearance().TitleBar != 0 {
			ui.Row(c, func() {}, layout.H(32))
		}
		if unread := len(w.attention.Unread()); unread > 0 {
			ui.Tooltip(c, "需要处理", func() { ui.Tag(c, fmt.Sprint(unread)).Color("error").Size(ui.Small) })
		}
		ui.Scroll(c, func() {
			for _, session := range w.state.Sessions {
				ui.Key(c, session.ID, func() {
					ui.Tooltip(c, session.Name, func() {
						box := ui.Row(c, func() { w.sessionAppearance(session).marker(c) }, layout.Size(34, 28), layout.Center()).
							Semantics(a11y.RoleButton, session.Name).Radius(c.Theme.RadiusSM)
						if session.ID == w.view.session {
							box.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
						}
						if box.Focusable(input.CursorPointer).Clicked {
							w.showSession(session.ID)
						}
					})
				})
			}
		}, layout.Fill(), layout.MinH(0))
	}, layout.Fill(), layout.PadVH(4, 4), layout.Gap(4)).Bg(c.Theme.BgLayout)
}

func (w *Window) sessionRow(c *ui.Context, s model.Session, group string) geom.Rect {
	var rect geom.Rect
	ui.Key(c, group+"/"+s.ID, func() {
		state := w.sessionAppearance(s)
		path := homePath(w.home, s.Dir)
		title := s.Name
		command := ""
		if len(s.Panes) > 0 {
			command = s.Panes[0].LastCommand
		}
		full := sublabel(path, command)
		if command != "" {
			command = middleText(c, command, w.sidebarPixels()*.30)
		}
		room := w.sidebarPixels() - 54 - text.Measure(sublabel("", command), metadataStyle(c), text.Options{NoWrap: true}).W
		branch := w.sessionBranch(s)
		metadata := hostLabel(s.HostID) + " · " + middleText(c, path, room)
		if branch != "" {
			metadata += " · " + branch
		}
		if branch == "" && command != "" {
			metadata += " · " + command
		}
		row := ui.Div(c, layout.PadVH(6, 8), layout.Gap(2))
		interaction := row.Focusable(input.CursorPointer)
		rect = row.Rect()
		row.Body(func() {
			ui.Row(c, func() {
				glyph, label := icon.Right, "展开 "+s.Name
				if w.sessionExpanded(s.ID) {
					glyph, label = icon.Down, "折叠 "+s.Name
				}
				if ui.IconButton(c, glyph, label).Size(18, 11).Clicked() {
					w.toggleSessionTree(s.ID)
				}
				state.marker(c)
				if w.renameID == s.ID {
					w.renameInput(c, s)
				} else {
					ui.Text(c, title).Strong().NoWrap().Ellipsis().Layout(layout.Fill(), layout.MinW(0))
				}
				state.badge(c)
				if w.client != nil {
					if interaction.Hovered || interaction.Focused || w.view.session == s.ID {
						w.sessionMenuButton(c, s)
					} else {
						ui.Row(c, func() {}, layout.W(20), layout.Shrink(0))
					}
				}
			}, layout.Gap(8), layout.Middle())
			ui.Text(c, metadata).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Ellipsis().Layout(layout.Margin(geom.Insets{Left: 41}))
		})
		row.Semantics(a11y.RoleButton, title).A11y(func(node *a11y.Node) {
			node.Description = full + " · " + state.label
		})
		if w.client != nil {
			if point, ok := c.ContextMenuFor(row.ID()); ok {
				ui.ContextMenuAt(c, row.ID(), point, w.sessionActions(s), func(key string) { w.sessionAction(s, key) })
			}
		}
		if w.view.session == s.ID {
			row.A11yState(a11y.Selected).Bg(c.Theme.ItemSelectedBg)
		} else if interaction.Hovered {
			row.Bg(c.Theme.ItemHoverBg)
		}
		row.Radius(c.Theme.RadiusSM)
		if interaction.FocusVisible {
			row.Border(1, c.Theme.FocusRing)
		}
		if interaction.Clicked {
			if interaction.Clicks == 2 && w.client != nil {
				w.sessionAction(s, "rename")
			} else {
				w.showSession(s.ID)
			}
		}
		if w.sessionExpanded(s.ID) {
			titles := sidebarPaneTitles(s)
			for _, id := range s.Root.Leaves() {
				if pane := s.Pane(id); pane != nil {
					w.sidebarPane(c, s, *pane, titles[id])
				}
			}
		}
	})
	return rect
}

func sidebarPaneTitles(s model.Session) map[string]string {
	leaves := s.Root.Leaves()
	titles := make(map[string]string, len(leaves))
	counts := make(map[string]int)
	directoryTitles := make(map[string]string)
	directoryCounts := make(map[string]int)
	for _, id := range leaves {
		pane := s.Pane(id)
		if pane == nil {
			continue
		}
		title := pane.LastCommand
		if title == "" {
			title = "终端"
		}
		titles[id] = title
		counts[title]++
		if dir := filepath.Base(pane.CurrentDir); filepath.IsAbs(pane.CurrentDir) && dir != string(filepath.Separator) {
			candidate := title + " · " + dir
			directoryTitles[id] = candidate
			directoryCounts[candidate]++
		}
	}
	used := make(map[string]bool)
	for _, id := range leaves {
		title, ok := titles[id]
		if !ok || counts[title] < 2 {
			continue
		}
		candidate := directoryTitles[id]
		if directoryCounts[candidate] != 1 || counts[candidate] > 0 || used[candidate] {
			for n := 1; ; n++ {
				candidate = fmt.Sprintf("%s %d", title, n)
				if counts[candidate] == 0 && !used[candidate] {
					break
				}
			}
		}
		titles[id] = candidate
		used[candidate] = true
	}
	return titles
}

func (w *Window) sidebarPane(c *ui.Context, s model.Session, pane model.Pane, title string) {
	ui.Key(c, pane.ID, func() {
		state := w.appearance(pane)
		shortStatus := state.label
		if event := w.attention.Latest[pane.ID]; event.Reason == model.Done && event.Duration > 0 {
			shortStatus += " " + event.Duration.Round(time.Second).String()
		}
		row := ui.Row(c, func() {
			state.marker(c)
			ui.Text(c, title).Size(c.Theme.FontSizeSM).NoWrap().Ellipsis().Layout(layout.Fill(), layout.MinW(0))
			ui.Text(c, shortStatus).Size(c.Theme.FontSizeSM).Secondary().NoWrap()
		}, layout.H(25), layout.PadVH(0, 6), layout.Margin(geom.Insets{Left: 24}), layout.Gap(6), layout.Middle())
		row.Semantics(a11y.RoleButton, "分屏 "+title).A11y(func(n *a11y.Node) { n.Description = s.Name + " · " + state.label })
		interaction := row.Focusable(input.CursorPointer)
		if w.view.session == s.ID && w.view.pane == pane.ID {
			row.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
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
