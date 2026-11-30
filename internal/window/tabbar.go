package window

import (
	"math"
	"slices"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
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

func (w *Window) tabbar(c *ui.Context) {
	var bounds []tabBounds
	ui.Row(c, func() {
		if w.sidebarCollapsed {
			if w.manager != nil && windowAppearance().TitleBar != 0 {
				ui.Row(c, func() {}, layout.W(38))
			}
			toolButton(c, icon.PanelLeft, "展开侧栏", false, w.toggleSidebar)
		}
		tabs := ui.ScrollH(c, func() {
			for _, id := range slices.Clone(w.tabs.ids) {
				if session := w.state.Session(id); session != nil {
					ui.Key(c, id, func() { bounds = append(bounds, w.drawTab(c, *session)) })
				}
			}
		}, layout.Fill(), layout.H(32), layout.MinW(0), layout.Gap(3))
		tabs.Semantics(a11y.RoleTabList, "会话标签")
		w.scrollActiveTab(tabs, bounds)
		w.finishTabDrag(c, tabs, bounds)
		w.tabOverflow(c)
		w.splitButtons(c)
	}, layout.H(36), layout.Gap(4), layout.Middle(), layout.PadVH(0, 6)).Bg(c.Theme.BgLayout)
}

func (w *Window) drawTab(c *ui.Context, s model.Session) tabBounds {
	state := w.sessionAppearance(s)
	tab := ui.Div(c, layout.Dir(layout.Row), layout.H(29), layout.MinW(84), layout.MaxW(175), layout.Shrink(0), layout.Middle(), layout.Gap(6), layout.PadVH(0, 7))
	tab.Semantics(a11y.RoleTab, s.Name).A11yState(a11y.Selectable)
	tab.A11y(func(node *a11y.Node) { node.Description = state.label })
	interaction := tab.Focusable(input.CursorPointer)
	bounds := tab.Rect()
	pointer, _ := c.Pointer()
	if interaction.PressedNow {
		w.tabDrag = tabDrag{id: s.ID, start: pointer}
	}
	if w.tabDrag.id == s.ID && c.Dragging(tab.ID()) && math.Abs(float64(pointer.X-w.tabDrag.start.X)) > ui.DragSlop {
		w.tabDrag.moving = true
	}
	close := false
	tab.Body(func() {
		state.marker(c)
		label := ui.Text(c, s.Name).NoWrap().Ellipsis().Layout(layout.Fill(), layout.MinW(0))
		if state.attention {
			label.Strong()
		}
		close = ui.IconButton(c, icon.Close, "关闭标签 "+s.Name).Size(19, 12).Clicked()
	})
	switch {
	case w.tabs.active == s.ID:
		tab.A11yState(a11y.Selected).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary)
	case interaction.Hovered:
		tab.Bg(c.Theme.ItemHoverBg)
	}
	if w.tabDrag.id == s.ID && w.tabDrag.moving {
		tab.Bg(c.Theme.ItemSelectedBg)
	}
	if interaction.FocusVisible {
		tab.Border(1, c.Theme.FocusRing)
	}
	tab.Radius(c.Theme.RadiusSM)
	if point, ok := c.ContextMenuFor(tab.ID()); ok {
		items := []ui.MenuItem{
			{Key: "close", Label: "关闭标签"},
			{Key: "other", Label: "关闭其他标签", Disabled: len(w.tabs.ids) < 2},
			{Key: "right", Label: "关闭右侧标签", Disabled: slices.Index(w.tabs.ids, s.ID) == len(w.tabs.ids)-1},
			{Key: "locate", Label: "在侧栏中定位"},
		}
		ui.ContextMenuAt(c, tab.ID(), point, items, func(key string) {
			switch key {
			case "close":
				w.closeTab(s.ID)
			case "other":
				w.closeOtherTabs(s.ID)
			case "right":
				w.closeTabsRight(s.ID)
			case "locate":
				w.revealSession(s)
			}
		})
	}
	if close || c.MiddlePressed(tab.ID()) {
		w.closeTab(s.ID)
	} else if interaction.Clicked && !w.tabDrag.moving && w.tabs.active != s.ID {
		w.showSession(s.ID)
	}
	return tabBounds{id: s.ID, rect: bounds}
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
				w.tabs.move(drag.id, tab.id)
				w.persistSidebar()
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
	for _, id := range w.tabs.ids {
		if session := w.state.Session(id); session != nil {
			items = append(items, ui.MenuItem{Key: id, Label: session.Name})
		}
	}
	selection := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Body(func() {
		ui.Disabled(c, len(items) == 0, func() { ui.IconButton(c, icon.Down, "全部打开的标签").Size(26, 13) })
	}).Clicked()
	if selection != "" {
		w.showSession(selection)
	}
}

func (w *Window) revealSession(session model.Session) {
	if w.sidebarCollapsed {
		w.toggleSidebar()
	}
	w.search = ""
	group := "host:" + session.HostID
	if session.HostID == "" {
		group = "host:local"
	}
	if w.sessionAppearance(session).attention {
		group = "attention"
	}
	if w.collapsedGroups[group] {
		w.toggleGroup(group)
	}
	w.locateSession = session.ID
	w.showSession(session.ID)
}

func (w *Window) closeCurrentPane() {
	w.closePane(w.view.pane)
}

func (w *Window) closePane(pane string) {
	session := w.state.Session(w.view.session)
	if session == nil {
		return
	}
	if len(session.Panes) == 1 {
		w.closeSession, w.closeID = true, session.ID
		return
	}
	w.call(ipc.Control{Op: "closePane", SessionID: session.ID, PaneID: pane}, func(ipc.Result) { w.focusPending = true })
}
