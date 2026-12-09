package window

import (
	"crypto/rand"
	"fmt"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

var ansiColorKeys = [8]string{"scheme.black", "scheme.red", "scheme.green", "scheme.yellow", "scheme.blue", "scheme.magenta", "scheme.cyan", "scheme.white"}

func (w *Window) openSchemeEditor(scheme terminalScheme, copyScheme bool) {
	if copyScheme {
		scheme.ID = "custom-" + rand.Text()
		scheme.Name = i18n.Text("scheme.copyName", "name", scheme.Name)
	}
	w.appearanceView.draft = &scheme
	w.invalidate()
}

func (w *Window) saveSchemeDraft(dark bool) {
	scheme := *w.appearanceView.draft
	scheme.Name = strings.TrimSpace(scheme.Name)
	if !scheme.valid() {
		return
	}
	scheme.Dark = darkSchemeBackground(theme.Hex(scheme.Background))
	prefs := w.terminalAppearance()
	prefs.Custom = putTerminalScheme(prefs.Custom, scheme)
	if dark {
		prefs.DarkID = scheme.ID
	} else {
		prefs.LightID = scheme.ID
	}
	w.appearanceView.draft = nil
	w.setTerminalAppearance(prefs, prefs.WindowFollows)
}

func putTerminalScheme(custom []terminalScheme, scheme terminalScheme) []terminalScheme {
	next := append([]terminalScheme(nil), custom...)
	for i, previous := range next {
		if previous.ID == scheme.ID {
			next[i] = scheme
			return next
		}
	}
	return append(next, scheme)
}

func (w *Window) drawTerminalSchemeEditor(c *ui.Context) {
	draft := w.appearanceView.draft
	dark := w.appearanceDarkSlot(c.Theme.Dark)
	ui.Row(c, func() {
		ui.Text(c, i18n.Text("scheme.edit")).Size(16).Weight(text.Medium).Layout(layout.Grow(1))
		if ui.Button(c, i18n.Text("hooks.cancel")).Small().Clicked() {
			w.appearanceView.draft = nil
			c.Invalidate()
		}
		if ui.Button(c, i18n.Text("scheme.save")).Small().Primary().Disabled(!draft.valid()).Clicked() {
			w.saveSchemeDraft(dark)
			c.Invalidate()
		}
	}, layout.Middle(), layout.Gap(6))
	ui.Input(c, &draft.Name).A11yLabel(i18n.Text("scheme.name")).Placeholder(i18n.Text("scheme.name")).MaxLength(64)

	direction := layout.Column
	if c.Size().W >= 1050 {
		direction = layout.Row
	}
	ui.Div(c, layout.Dir(direction), layout.MinW(0), layout.Gap(16)).Body(func() {
		ui.Column(c, func() {
			terminalSchemeColors(c, draft)
		}, layout.Grow(1), layout.MinW(0), layout.Gap(10))
		options := []layout.Option{layout.MinW(0), layout.Gap(8)}
		if direction == layout.Row {
			options = append(options, layout.W(225), layout.Shrink(0))
		}
		ui.Column(c, func() {
			ui.Text(c, i18n.Text("scheme.preview")).Size(16).Weight(text.Medium)
			terminalSchemePreview(c, *draft, 1, w.terminalAppearance().Cursor)
		}, options...)
	})
}

func terminalSchemeColors(c *ui.Context, draft *terminalScheme) {
	values := draft.colors()
	names := []string{i18n.Text("scheme.background"), i18n.Text("scheme.foreground"), i18n.Text("scheme.cursor"), i18n.Text("scheme.selection")}
	drawFields := func(from, to int) {
		ui.Row(c, func() {
			for i := from; i < to; i++ {
				name := ""
				switch {
				case i < len(names):
					name = names[i]
				default:
					name = fmt.Sprintf("%s %d", i18n.Text(ansiColorKeys[(i-4)%8]), i-4)
				}
				ui.Key(c, i, func() {
					drawSchemeColor(c, name, values[i], theme.Hex(draft.Background), i == 1 || i >= 4)
				})
			}
		}, layout.Gap(6), layout.WrapItems())
	}
	drawFields(0, 4)
	ui.Text(c, i18n.Text("scheme.standardColors")).Weight(text.Medium)
	drawFields(4, 12)
	ui.Text(c, i18n.Text("scheme.brightColors")).Weight(text.Medium)
	drawFields(12, 20)
	background := theme.Hex(draft.Background)
	var lowContrast []*string
	for _, value := range append([]*string{&draft.Foreground}, values[4:]...) {
		if theme.ContrastRatio(theme.Hex(*value), background) < 3 {
			lowContrast = append(lowContrast, value)
		}
	}
	if len(lowContrast) != 0 {
		ui.Row(c, func() {
			ui.Text(c, i18n.Count("scheme.lowContrast", len(lowContrast))).Color(c.Theme.Warning.Base)
			if ui.Button(c, i18n.Text("scheme.adjustContrast")).Small().Clicked() {
				for _, value := range lowContrast {
					*value = theme.HexString(contrastColor(theme.Hex(*value), background, 3))
				}
				c.Invalidate()
			}
		}, layout.Middle(), layout.Gap(6))
	}
}

func drawSchemeColor(c *ui.Context, name string, value *string, background theme.Color, checkContrast bool) {
	color := theme.Hex(*value)
	ratio := theme.ContrastRatio(color, background)
	box := ui.Div(c, layout.W(112), layout.Pad(4), layout.Gap(3)).Radius(4)
	if checkContrast && ratio < 3 {
		box.Border(1, c.Theme.Warning.Base)
	}
	box.Body(func() {
		ui.Text(c, name).Size(11)
		if dismissibleColorPicker(c, func() *ui.ColorPickerW {
			return ui.ColorPicker(c, &color).NoAlpha().Format("hex").ShowText().Size(ui.Small).A11yLabel(i18n.Text("scheme.colorLabel", "name", name))
		}) {
			*value = theme.HexString(color)
			c.Invalidate()
		}
		if checkContrast && ratio < 3 {
			ui.Text(c, fmt.Sprintf("%.1f∶1", ratio)).Size(10).Color(c.Theme.Warning.Base)
		}
	})
}
