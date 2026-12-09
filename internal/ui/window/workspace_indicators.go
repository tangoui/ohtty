package window

import (
	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/theme"
)

const (
	sidebarSessionHeight = 32
	sidebarChildHeight   = 28
	// sidebarTreeIndent puts a tab row's icon under its session's title;
	// sidebarTreeGuide is the session icon's centre, where the guide runs.
	sidebarTreeIndent  = 24
	sidebarTreeGuide   = 15.5
	sidebarGroupHeight = 28
	workspaceDotSize   = 6
)

func (w *Window) tabVisualAgent(session model.Session, entry conversationTab) agent.ID {
	if entry.pane != nil {
		if brand := entry.pane.BrandAgent(); brand != "" {
			return brand
		}
	}
	if brand := w.tabBrandAgent(session, entry.tab); brand != "" {
		return brand
	}
	if entry.group != nil {
		return entry.group.provider
	}
	return ""
}

func (w *Window) workspaceTabIcon(c *ui.Context, entry conversationTab, brand agent.ID, status statusAppearance) {
	switch {
	case brand != "":
		agentBadge(c, brand, workspaceAgentIconSize)
	case entry.tab.IsTerminal():
		w.terminalStatusDot(c, status, entry.tab.HostID)
	default:
		glyphBadge(c, tabKindIcon(entry.tab.Kind), workspaceAgentIconSize)
	}
}

// badgeStatusDot draws an icon badge with a red dot on its top-right corner
// while anything under the row waits for the user or failed, so a session
// row shows it whether or not its tabs are unfolded.
func badgeStatusDot(c *ui.Context, status statusAppearance, badge func()) {
	box := ui.Div(c, layout.Size(workspaceAgentIconSize, workspaceAgentIconSize), layout.Shrink(0)).A11yHidden()
	box.Body(badge)
	if !status.sidebarProblem() {
		return
	}
	box.PaintOver(func(list *paint.List, r geom.Rect) {
		const dot, ring = float32(7), float32(1.5)
		outer := geom.R(r.Right()-dot+ring, r.Y-ring, dot+ring*2, dot+ring*2)
		list.Fill(outer, geom.Rad(outer.W/2), c.Theme.BgContainer)
		inner := outer.Inset(geom.All(ring))
		list.Fill(inner, geom.Rad(inner.W/2), c.Theme.Error.Base)
	})
}

func (a statusAppearance) sidebarProblem() bool {
	return a.waiting || a.tag == "error" || a.shape == markerRing || a.shape == markerSquare
}

func (a statusAppearance) sidebarDone() bool {
	return a.tag == "success" || a.exited
}

func (w *Window) terminalStatusDot(c *ui.Context, status statusAppearance, hostID string) {
	color := c.Theme.TextTertiary
	switch {
	case status.sidebarProblem():
		color = c.Theme.Error.Base
	case status.sidebarDone():
		color = c.Theme.Success.Base
	case status.tag == "processing":
		color = theme.Hex("#2563eb")
		if c.Theme.Dark {
			color = theme.Hex("#60a5fa")
		}
	}
	ui.Row(c, func() {
		hostColor, hasHostColor := sshHostColor(w.state.SSHHost(hostID))
		dot := func() {
			ui.Div(c, layout.Size(workspaceDotSize, workspaceDotSize), layout.Shrink(0)).Bg(color).Radius(workspaceDotSize / 2).A11yHidden()
		}
		if hasHostColor {
			ui.Row(c, dot, layout.Size(10, 10), layout.Center(), layout.Middle(), layout.Shrink(0)).
				Radius(5).Border(1, hostColor).A11yHidden()
		} else {
			dot()
		}
	}, layout.Size(workspaceAgentIconSize, workspaceAgentIconSize), layout.Center(), layout.Middle(), layout.Shrink(0)).A11yHidden()
}

// workingSpinner turns for as long as an agent works on a turn.
func workingSpinner(c *ui.Context, label string) {
	ui.Tooltip(c, label, func() {
		ui.Spin(c).Indicator(lucide.LoaderCircle).IndicatorSize(12)
	})
}

func sidebarStatusMarker(c *ui.Context, status statusAppearance) {
	// A tooltip names the bare mark, which alone does not say what to do.
	switch {
	case status.working:
		workingSpinner(c, status.label)
	case status.attention:
		// An unread alert names itself, as on the session row.
		statusTag(c, status)
	case status.sidebarProblem():
		ui.Tooltip(c, status.label, func() {
			ui.Div(c, layout.Size(workspaceDotSize, workspaceDotSize), layout.Shrink(0)).
				Bg(c.Theme.Error.Base).Radius(workspaceDotSize / 2).A11yHidden()
		})
	case status.sidebarDone():
		ui.Tooltip(c, i18n.Text("sidebar.doneHint"), func() {
			ui.Icon(c, lucide.Check).Size(12).Color(c.Theme.TextTertiary)
		})
	}
}

func sidebarModeMarker(c *ui.Context, chat, selected bool) {
	glyph := lucide.Terminal
	if chat {
		glyph = lucide.CircleDashed
	}
	marker := ui.Row(c, func() {
		ui.Icon(c, glyph).Size(13).Color(c.Theme.TextTertiary)
	}, layout.Size(18, 18), layout.Center(), layout.Middle(), layout.Shrink(0)).Radius(5).A11yHidden()
	if selected {
		marker.Bg(c.Theme.ItemHoverBg)
	}
}

func styleSelectedSidebarRow(c *ui.Context, row *ui.Box) {
	row.Bg(activeTabBackground(c.Theme)).Border(1, c.Theme.BorderSecondary).
		Shadow([]paint.Shadow{{Y: 1, Blur: 2, Color: theme.RGBA(0, 0, 0, .05)}})
}
