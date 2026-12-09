package window

import (
	"math"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/text"
)

func agentBadge(c *ui.Context, id agent.ID, size float32) {
	mark := agent.Icon(id)
	scale := int(math.Ceil(float64(c.PixelScale() * size / 24)))
	box := ui.Div(c, layout.Size(size, size), layout.Center(), layout.Middle(), layout.Shrink(0)).A11yHidden()
	if img := mark.Image(c.Theme.Dark, scale); img != nil {
		box.PaintOver(func(list *paint.List, rect geom.Rect) { list.DrawImage(img, rect, geom.Rad(size/4)) })
		return
	}
	box.Bg(c.Theme.ItemHoverBg).Radius(size / 4).Body(func() {
		ui.Text(c, mark.Initial).Size(size / 2).Weight(text.Semibold).Secondary()
	})
}

// glyphBadge draws a line icon on the same rounded tile as agentBadge, so
// rows that mix agent marks and tab-kind icons line up at one visual size.
func glyphBadge(c *ui.Context, glyph *icon.Icon, size float32) {
	ui.Div(c, layout.Size(size, size), layout.Center(), layout.Middle(), layout.Shrink(0)).A11yHidden().
		Bg(c.Theme.ItemHoverBg).Radius(size / 4).Body(func() {
		ui.Icon(c, glyph).Size(size * 0.72).Color(c.Theme.TextSecondary)
	})
}

func agentMenuIcon(c *ui.Context, id agent.ID) *icon.Icon {
	mark := agent.Icon(id)
	if img := mark.Image(c.Theme.Dark, int(math.Ceil(float64(c.PixelScale()*16/24)))); img != nil {
		return icon.FromImage(string(id), img, false)
	}
	return nil
}

func (w *Window) tabBrandAgent(session model.Session, tab model.Tab) agent.ID {
	if tab.Kind == model.ChatTab {
		return w.state.Conversations[tab.ConversationID].Key.AgentID
	}
	if tab.IsTerminal() {
		if pane := w.tabCaptionPane(session, tab); pane != nil {
			return pane.BrandAgent()
		}
	}
	return ""
}
