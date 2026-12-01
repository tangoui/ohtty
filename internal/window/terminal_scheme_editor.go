package window

import (
	"crypto/rand"
	"fmt"
	"strings"

	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

var ansiColorNames = [8]string{"黑", "红", "绿", "黄", "蓝", "品红", "青", "白"}

func (w *Window) openSchemeEditor(scheme terminalScheme, copyScheme bool) {
	if copyScheme {
		scheme.ID = "custom-" + rand.Text()
		scheme.Name = "我的 " + scheme.Name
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
	scheme.Dark = theme.ContrastRatio(theme.Hex("#ffffff"), theme.Hex(scheme.Background)) >
		theme.ContrastRatio(theme.Hex("#000000"), theme.Hex(scheme.Background))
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
		ui.Text(c, "编辑配色").Size(16).Weight(text.Medium).Layout(layout.Grow(1))
		if ui.Button(c, "取消").Small().Clicked() {
			w.appearanceView.draft = nil
			c.Invalidate()
		}
		if ui.Button(c, "保存").Small().Primary().Disabled(!draft.valid()).Clicked() {
			w.saveSchemeDraft(dark)
			c.Invalidate()
		}
	}, layout.Middle(), layout.Gap(6))
	ui.Input(c, &draft.Name).A11yLabel("配色名称").Placeholder("配色名称").MaxLength(64)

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
			ui.Text(c, "预览").Size(16).Weight(text.Medium)
			terminalSchemePreview(c, *draft, 1, w.terminalAppearance().Cursor)
		}, options...)
	})
}

func terminalSchemeColors(c *ui.Context, draft *terminalScheme) {
	values := draft.colors()
	names := []string{"背景", "文字", "光标", "选区"}
	drawFields := func(from, to int) {
		ui.Row(c, func() {
			for i := from; i < to; i++ {
				name := ""
				switch {
				case i < len(names):
					name = names[i]
				default:
					name = fmt.Sprintf("%s %d", ansiColorNames[(i-4)%8], i-4)
				}
				ui.Key(c, i, func() {
					drawSchemeColor(c, name, values[i], theme.Hex(draft.Background), i == 1 || i >= 4)
				})
			}
		}, layout.Gap(6), layout.WrapItems())
	}
	drawFields(0, 4)
	ui.Text(c, "普通色 0–7").Weight(text.Medium)
	drawFields(4, 12)
	ui.Text(c, "亮色 8–15").Weight(text.Medium)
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
			ui.Text(c, fmt.Sprintf("%d 个颜色低于 3∶1", len(lowContrast))).Color(c.Theme.Warning.Base)
			if ui.Button(c, "自动调亮").Small().Clicked() {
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
		if ui.ColorPicker(c, &color).NoAlpha().Format("hex").ShowText().Size(ui.Small).A11yLabel(name + "颜色").Changed() {
			*value = theme.HexString(color)
			c.Invalidate()
		}
		if checkContrast && ratio < 3 {
			ui.Text(c, fmt.Sprintf("%.1f∶1", ratio)).Size(10).Color(c.Theme.Warning.Base)
		}
	})
}
