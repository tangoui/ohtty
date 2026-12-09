package window

import (
	"github.com/tangoui/ohtty/internal/core/i18n"
	"strconv"

	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/theme"
)

const dividerSize = 6

type paneSplit struct {
	name                string
	firstMin, secondMin float32
	preferred, initial  float32
	legacyPixels        float32
	proportional        bool
	fromEnd             bool
	vertical            bool
	windowSized         bool
	visible             bool
	fixed               bool
	commit              func(float32)
}

type dividerDrag struct {
	holding bool
	origin  float32
	start   float32
}

func (s paneSplit) extent(r geom.Rect) float32 {
	if s.vertical {
		return r.H
	}
	return r.W
}

func (s paneSplit) limits(total float32) (float32, float32) {
	minimum := s.firstMin + s.secondMin
	if total < minimum {
		// An unusually deep split tree may not fit into the current window.
		// Share that shortage by subtree size until the window grows again.
		first := total * s.firstMin / minimum
		return first, first
	}
	return s.firstMin, total - s.secondMin
}

func (s paneSplit) body(c *ui.Context, first, second func()) {
	row := ui.Row
	size := layout.W
	axis := func(p geom.Point) float32 { return p.X }
	rtl := c.IsRTL() && !s.vertical
	cursor, orientation := input.CursorResizeEW, a11y.Vertical
	if s.vertical {
		row, size = ui.Column, layout.H
		axis = func(p geom.Point) float32 { return p.Y }
		cursor, orientation = input.CursorResizeNS, a11y.Horizontal
	}
	box := ui.Div(c, layout.Fill(), layout.MinW(0), layout.MinH(0))
	length := s.extent(box.Rect())
	if s.windowSized || length == 0 {
		window := c.Size()
		length = s.extent(geom.R(0, 0, window.W, window.H))
	}
	total := max(1, length-dividerSize)
	lo, hi := s.limits(total)
	clamp := func(value float32) float32 { return max(lo, min(hi, value)) }
	toPixels := func(value float32) float32 {
		if s.proportional {
			return value * total
		}
		if s.fromEnd {
			return total - value
		}
		return value
	}
	position := s.preferred
	if position == 0 {
		position = s.initial
	}
	position = toPixels(position)
	if s.preferred == 0 && s.legacyPixels > 0 {
		position = s.legacyPixels
	}
	position = clamp(position)
	preview, showPreview := position, false
	token := c.ThemeFor(theme.CompSplitter).Components.Splitter

	box.Body(func() {
		row(c, func() {
			ui.Column(c, first, size(position), layout.Stretch(), layout.Shrink(0), layout.MinW(0), layout.MinH(0)).Clip()
			bar := ui.Div(c, size(dividerSize), layout.Stretch(), layout.Shrink(0)).
				Semantics(a11y.RoleSeparator, s.name).A11yState(orientation)
			color := token.BarColor
			if s.visible {
				color = c.Theme.BorderSecondary
			}
			if !s.fixed {
				action := bar.Focusable(cursor)
				bar.A11y(func(node *a11y.Node) {
					node.HasRange = true
					node.ValueNow, node.ValueMin, node.ValueMax = float64(100*position/total), float64(100*lo/total), float64(100*hi/total)
					node.Step = float64(1000 / total)
					node.Actions |= a11y.Increment | a11y.Decrement | a11y.SetValue
					node.Description = i18n.Text("splitter.resetSize")
				})
				drag := ui.State[dividerDrag](c, bar.ID(), nil)
				pointer, _ := c.Pointer()
				if action.PressedNow && c.Dragging(bar.ID()) && !drag.holding {
					drag.holding, drag.origin, drag.start = true, axis(pointer), position
					for _, event := range c.PointerEvents() {
						if event.Kind == input.Press && bar.Rect().Contains(event.Pos) {
							drag.origin = axis(event.Pos)
							break
						}
					}
				}
				next, changed := position, false
				if drag.holding {
					delta := axis(pointer) - drag.origin
					if rtl {
						delta = -delta
					}
					preview = clamp(drag.start + delta)
					if c.Dragging(bar.ID()) {
						c.KeepPointer(bar.ID())
						showPreview = preview != position
					} else {
						drag.holding = false
						if !c.PointerCancelled(bar.ID()) && !action.Clicked {
							next, changed = preview, preview != position
						}
					}
				}
				reset := action.Clicked && action.Clicks == 2
				if action.Focused {
					next, changed, reset = dividerKeys(c, bar.ID(), s.vertical, rtl, total, next, changed, reset)
				}
				if reset {
					s.commit(s.initial)
					c.Invalidate()
				} else if changed && clamp(next) != position {
					next = clamp(next)
					if s.proportional {
						next /= total
					} else if s.fromEnd {
						next = total - next
					}
					s.commit(next)
					c.Invalidate()
				}
				if action.FocusVisible || action.Hovered || drag.holding {
					color = token.BarHoverColor
					if s.visible {
						color = c.Theme.TextTertiary
					}
				}
			}
			bar.PaintOver(func(list *paint.List, r geom.Rect) {
				drawDivider(list, r, s.vertical, s.extent(r)/2, color)
			})
			ui.Column(c, second, layout.Grow(1), layout.Basis(0), layout.Stretch(), layout.MinW(0), layout.MinH(0)).Clip()
		}, layout.Fill(), layout.MinW(0), layout.MinH(0))
	})
	invalidate := c.Invalidator()
	box.PaintOver(func(list *paint.List, r geom.Rect) {
		if !s.windowSized && length != s.extent(r) {
			invalidate()
		}
		if showPreview {
			offset := preview + dividerSize/2
			if rtl {
				offset = r.W - offset
			}
			drawDivider(list, r, s.vertical, offset, token.PreviewColor)
		}
	})
}

func drawDivider(list *paint.List, r geom.Rect, vertical bool, position float32, color theme.Color) {
	if vertical {
		r.Y, r.H = r.Y+position-.5, 1
	} else {
		r.X, r.W = r.X+position-.5, 1
	}
	list.Fill(r, geom.Radii{}, color)
}

func dividerKeys(c *ui.Context, id ui.ID, vertical, rtl bool, total, next float32, changed, reset bool) (float32, bool, bool) {
	if action, arg, ok := c.A11yAction(id); ok {
		c.KeysFor(id)
		switch action {
		case a11y.Increment:
			return next + 10, true, reset
		case a11y.Decrement:
			return next - 10, true, reset
		case a11y.SetValue:
			if value, err := strconv.ParseFloat(arg, 32); err == nil && value >= 0 && value <= 100 {
				return float32(value/100) * total, true, reset
			}
		}
	}
	prev, after := input.KeyLeft, input.KeyRight
	if vertical {
		prev, after = input.KeyUp, input.KeyDown
	} else if rtl {
		prev, after = after, prev
	}
	for _, key := range c.KeysFor(id) {
		if !key.Down {
			continue
		}
		switch key.Key {
		case prev:
			next, changed = next-10, true
		case after:
			next, changed = next+10, true
		case input.KeyHome:
			next, changed = 0, true
		case input.KeyEnd:
			next, changed = total, true
		case input.KeyEnter:
			reset = true
		}
	}
	return next, changed, reset
}
