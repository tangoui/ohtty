package window

import (
	"runtime"
	"slices"
	"sort"

	"github.com/tangoui/ohtty/internal/core/i18n"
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

const paletteRowHeight = 32

type paletteState struct {
	query, active string
	pending       paletteSubmit
}

type paletteSubmit uint8

const (
	paletteNoSubmit paletteSubmit = iota
	paletteOpenResult
	paletteOpenAlternate
)

type paletteOptions struct {
	title, placeholder, shortcut string
	alternate                    bool
	resultRole                   a11y.Role
	results                      func(query string, changed bool) paletteResults
	choose                       func(value string, alternate bool)
}

type paletteResults struct {
	rows             []paletteRow
	status           string
	waiting, limited bool
}

type paletteRow struct {
	value, label, description, accessible, group, shortcut string
	icon                                                   *icon.Icon
	color                                                  theme.Color
	strong, disabled                                       bool
	spans                                                  []ui.Span
}

func paletteShortcut(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

func showPalette(c *ui.Context, open *bool, state *paletteState, opts paletteOptions) {
	th := c.Theme
	width := chooserWidth.fit(c.Size().W)
	var picked string
	var alternate bool
	local := *th
	modal := &local.Components.Modal
	modal.Padding, modal.PaddingBlock, modal.HeaderMarginBottom = 0, 0, 0
	modal.Radius, modal.ContentBg, modal.BorderColor = 12, th.BgElevated, th.Border
	modal.MaskBg = theme.RGBA(0, 0, 0, .09)
	modal.Shadow = []paint.Shadow{{Y: 10, Blur: 30, Color: theme.RGBA(0, 0, 0, .20)}}
	c.Theme = &local
	adaptiveModal(c, open, opts.title, chooserWidth).Top(max(panelMargin, c.Size().H*.12)).
		NoFooter().Closable(false).Header(func() {}).Body(func() {
		var field *ui.InputW
		ui.Row(c, func() {
			ui.Icon(c, lucide.Search).Size(18).Color(th.TextSecondary)
			field = ui.Input(c, &state.query).Size(ui.Large).Borderless().Placeholder(opts.placeholder).
				A11yLabel(opts.placeholder).Layout(layout.Grow(1), layout.MinW(0))
			if opts.shortcut != "" {
				paletteKeyHint(c, opts.shortcut)
			}
		}, layout.H(52), layout.PadVH(0, 16), layout.Gap(6), layout.Middle())
		paletteRule(c)
		changed := field.Changed()
		result := opts.results(state.query, changed)
		if changed {
			state.active, state.pending = "", paletteNoSubmit
		}
		active := slices.IndexFunc(result.rows, func(row paletteRow) bool { return row.value == state.active && !row.disabled })
		if active == -1 {
			active = slices.IndexFunc(result.rows, func(row paletteRow) bool { return !row.disabled })
		}
		before := active
		alternateKey := false
		for _, ev := range c.EventsFor(field.ID()) {
			key, ok := ev.(input.KeyEvent)
			if ok && key.Down {
				if key.Key == input.KeyEnter {
					alternateKey = opts.alternate && key.Mods.Shortcut()
				}
				active = paletteMoveSelection(result.rows, active, key)
			}
		}
		if field.Submitted() {
			state.pending = paletteOpenResult
			if alternateKey {
				state.pending = paletteOpenAlternate
			}
		}
		if active >= 0 {
			state.active = result.rows[active].value
			if state.pending != paletteNoSubmit {
				picked = state.active
				alternate = state.pending == paletteOpenAlternate
			}
		}
		if !result.waiting || picked != "" {
			state.pending = paletteNoSubmit
		}
		if len(result.rows) == 0 {
			ui.Row(c, func() {
				ui.Text(c, result.status).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0))
			}, layout.PadVH(17, 16)).Semantics(a11y.RoleStatus, result.status)
		} else if clicked := paletteList(c, opts, result.rows, active, width, changed, active != before); clicked != "" {
			picked = clicked
			alternate = false
		}
		paletteRule(c)
		paletteFooter(c, result, opts.alternate)
	})
	c.Theme = th
	if !*open {
		*state = paletteState{}
	} else if picked != "" {
		*open = false
		*state = paletteState{}
		opts.choose(picked, alternate)
		c.Invalidate()
	}
}

func paletteMoveSelection(rows []paletteRow, active int, key input.KeyEvent) int {
	if key.Mods == input.ModCtrl {
		switch key.Key {
		case input.KeyN, input.KeyJ:
			key.Key = input.KeyDown
		case input.KeyP, input.KeyK:
			key.Key = input.KeyUp
		}
	}
	start, step := 0, 1
	switch key.Key {
	case input.KeyDown:
		start = active + 1
	case input.KeyUp:
		start, step = active-1, -1
	case input.KeyHome:
	case input.KeyEnd:
		start, step = len(rows)-1, -1
	default:
		return active
	}
	for i := start; i >= 0 && i < len(rows); i += step {
		if !rows[i].disabled {
			return i
		}
	}
	return active
}

func paletteList(c *ui.Context, opts paletteOptions, rows []paletteRow, active int, width float32, reset, reveal bool) string {
	var clicked string
	var activeID ui.ID
	maxHeight := min(float32(paletteRowHeight*12+12), panelBodyHeight(c.Size().H, 90))
	list := ui.Scroll(c, func() {
		for start := 0; start < len(rows); {
			end := start + 1
			for end < len(rows) && rows[end].group == rows[start].group {
				end++
			}
			group := rows[start].group
			ui.Key(c, group, func() {
				body := func() {
					if group != "" {
						ui.Row(c, func() {
							ui.Text(c, group).Secondary().Size(c.Theme.FontSizeSM).Strong().NoWrap().Ellipsis()
						}, layout.PadVH(5, 9))
					}
					for i := start; i < end; i++ {
						row := rows[i]
						ui.Key(c, row.value, func() {
							box := renderPaletteRow(c, row, opts.resultRole, i == active, width-56)
							if i == active {
								activeID = box.ID()
							}
							if !row.disabled && box.Clicked() {
								clicked = row.value
							}
						})
					}
				}
				if group == "" {
					body()
				} else {
					ui.Column(c, body).Semantics(a11y.RoleGroup, group)
				}
			})
			start = end
		}
	}, layout.MaxH(maxHeight), layout.PadVH(6, 8), layout.MinW(0))
	if opts.resultRole == a11y.RoleOption {
		list.Semantics(a11y.RoleListbox, opts.placeholder)
	}
	if reset {
		list.ScrollTo(0, 0)
	}
	if reveal && activeID != 0 {
		c.ScrollIntoView(list.ID(), activeID)
	}
	return clicked
}

func renderPaletteRow(c *ui.Context, row paletteRow, role a11y.Role, selected bool, width float32) *ui.Box {
	th := c.Theme
	fg, iconColor := th.Text, row.color
	if iconColor.A == 0 {
		iconColor = th.TextSecondary
	}
	if row.disabled {
		fg, iconColor = th.TextDisabled, th.TextDisabled
	}
	box := ui.Row(c, func() {
		if row.icon != nil {
			ui.Icon(c, row.icon).Size(16).Color(iconColor)
		}
		if len(row.spans) != 0 {
			paletteMarkedLabel(c, row.spans, fg)
		} else {
			label := ui.Text(c, row.label).Color(fg).NoWrap().Ellipsis().Layout(layout.MinW(0))
			if row.strong {
				label.Strong()
			}
		}
		if row.description != "" {
			style := c.TextStyle(th.FontSizeSM, text.Regular)
			labelWidth := text.Width(row.label, c.TextStyle(th.FontSize, text.Regular))
			descriptionWidth := min(width*.55, max(width*.25, width-labelWidth-12))
			if display := paletteMiddleEllipsis(row.description, descriptionWidth, style); display != "" {
				ui.Text(c, display).Size(th.FontSizeSM).Secondary().NoWrap().Layout(layout.Shrink(0))
			}
		}
		if row.shortcut != "" {
			ui.Div(c, layout.Grow(1))
			ui.Text(c, row.shortcut).Size(th.FontSizeSM).Secondary().NoWrap().Layout(layout.Shrink(0))
		}
	}, layout.H(paletteRowHeight), layout.Shrink(0), layout.Gap(9), layout.Middle(), layout.PadVH(0, 9)).Radius(6)
	name := row.accessible
	if name == "" {
		name = row.label
	}
	box.Semantics(role, name)
	if row.disabled {
		return box.A11yState(a11y.Disabled)
	}
	box.A11yState(a11y.Selectable)
	if selected {
		bg := theme.Hex("#eaf0ff")
		if th.Dark {
			bg = theme.Hex("#29354e")
		}
		box.Bg(bg).A11yState(a11y.Selected)
	} else if box.Hovered() {
		box.Bg(th.ItemHoverBg)
	}
	return box
}

func paletteMarkedLabel(c *ui.Context, spans []ui.Span, fg theme.Color) {
	style := c.TextStyle(c.Theme.FontSize, text.Weight(c.Theme.FontWeightStrong))
	mark := theme.Hex("#ccdafe")
	if c.Theme.Dark {
		mark = theme.Hex("#465b89")
	}
	var runs []*text.Layout
	var width float32
	for _, span := range spans {
		run := text.Shape(span.Text, style, text.Options{NoWrap: true})
		width += run.Width
		runs = append(runs, run)
	}
	ui.Custom(c, func(_, _ float32) geom.Size { return geom.Size{W: width, H: c.Theme.FontSize + 8} }, func(l *paint.List, r geom.Rect) {
		x := r.X
		for i, run := range runs {
			if x >= r.Right() {
				break
			}
			y := r.Y + (r.H-run.Height)/2
			if spans[i].Mark {
				l.Fill(geom.Rect{X: x, Y: y + 1, W: run.Width, H: run.Height - 2}, geom.Rad(3), mark)
			}
			l.Glyphs(geom.Pt(x, y), run.Glyphs, fg)
			x += run.Width
		}
	}, layout.MinW(0)).Clip().A11yHidden()
}

func paletteMiddleEllipsis(value string, width float32, style text.Style) string {
	if text.Width(value, style) <= width {
		return value
	}
	if text.Width("…", style) > width {
		return ""
	}
	runes := []rune(value)
	shorten := func(keep int) string {
		return string(runes[:keep/2]) + "…" + string(runes[len(runes)-(keep+1)/2:])
	}
	return shorten(sort.Search(len(runes), func(keep int) bool {
		return text.Width(shorten(keep), style) > width
	}) - 1)
}

func paletteRule(c *ui.Context) {
	ui.Div(c, layout.H(1), layout.Shrink(0)).Bg(c.Theme.Border)
}

func paletteKeyHint(c *ui.Context, key string) {
	ui.Text(c, key).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Layout(layout.Shrink(0))
}

func paletteFooter(c *ui.Context, result paletteResults, alternate bool) {
	ui.Row(c, func() {
		keys := i18n.Text("palette.keys")
		if alternate {
			keys = i18n.Text("palette.fileTabKeys", "shortcut", paletteShortcut("↵"))
		}
		ui.Text(c, keys).Secondary().Size(c.Theme.FontSizeSM).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		if result.limited {
			paletteKeyHint(c, i18n.Text("palette.limitedResults", "count", len(result.rows)))
		} else {
			paletteKeyHint(c, i18n.Count("palette.results", len(result.rows)))
		}
	}, layout.H(34), layout.Middle(), layout.PadVH(0, 16), layout.Gap(12))
}
