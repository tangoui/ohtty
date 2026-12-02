package window

import (
	"fmt"
	"strconv"

	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/terminal"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type appearancePanel struct {
	slot, filter  string
	draft         *terminalScheme
	imported      []terminalScheme
	importIndex   string
	importDismiss draftDismiss
	importError   string
}

func (w *Window) appearanceDarkSlot(effectiveDark bool) bool {
	switch w.appearanceSetting {
	case "dark":
		return true
	case "light":
		return false
	}
	if w.appearanceView.slot != "" {
		return w.appearanceView.slot == "dark"
	}
	return effectiveDark
}

func (w *Window) selectTerminalScheme(dark bool, id string) {
	prefs := w.terminalAppearance()
	if dark {
		prefs.DarkID = id
	} else {
		prefs.LightID = id
	}
	w.setTerminalAppearance(prefs, prefs.WindowFollows)
}

func (w *Window) drawAppearanceSettings(c *ui.Context) {
	if w.appearanceView.draft != nil {
		w.drawTerminalSchemeEditor(c)
		return
	}
	wide := c.Size().W >= 1050
	direction := layout.Column
	if wide {
		direction = layout.Row
	}
	prefs := w.terminalAppearance()
	dark := w.appearanceDarkSlot(c.Theme.Dark)
	ui.Div(c, layout.Dir(direction), layout.MinW(0), layout.Gap(16)).Body(func() {
		ui.Column(c, func() {
			w.windowAppearanceControls(c)
			w.terminalSchemeGallery(c, dark)
		}, layout.Grow(1), layout.MinW(0), layout.Gap(16))
		options := []layout.Option{layout.MinW(0), layout.Gap(14)}
		if wide {
			options = append(options, layout.W(250), layout.Shrink(0))
		}
		ui.Column(c, func() {
			ui.Text(c, "预览").Size(16).Weight(text.Medium)
			terminalSchemePreview(c, prefs.scheme(dark), prefs.contrast(), prefs.Cursor)
			w.terminalAppearanceControls(c)
		}, options...)
	})
	w.appearanceSidebarSettings(c)
	w.drawTerminalSchemeImport(c, dark)
}

func (w *Window) windowAppearanceControls(c *ui.Context) {
	settingsGroup(c, "窗口",
		func() {
			mode := w.appearanceSetting
			settingsRow(c, "外观", "跟随系统时可分别指定浅色和深色终端配色", func() {
				if dismissibleSelect(c, func() *ui.SelectW {
					return ui.Select(c, &mode, []ui.Option{{Label: "跟随系统"}, {Label: "浅色", Value: "light"}, {Label: "深色", Value: "dark"}}).
						A11yLabel("颜色主题")
				}) {
					w.setAppearance(mode)
				}
			})
		},
		func() {
			settingsRow(c, "强调色", "应用到焦点、选中标签和窗口按钮", func() {
				ui.Row(c, func() {
					for _, option := range windowAccents {
						ui.Key(c, option.color, func() {
							prefs := w.terminalAppearance()
							selected := prefs.Accent == option.color || prefs.Accent == "" && option.color == windowAccents[0].color
							sw := ui.Div(c, layout.Size(18, 18), layout.Shrink(0)).Bg(theme.Hex(option.color)).Radius(9).
								Semantics(a11y.RoleButton, option.name)
							if selected {
								sw.Border(2, c.Theme.TextSecondary).A11yState(a11y.Selected)
							}
							action := sw.Focusable(input.CursorPointer)
							if action.FocusVisible {
								sw.Border(2, c.Theme.FocusRing)
							}
							if action.Clicked && !selected {
								prefs.Accent = option.color
								w.setTerminalAppearance(prefs, true)
							}
						})
					}
				}, layout.Gap(6), layout.Middle())
			})
		},
		func() {
			prefs := w.terminalAppearance()
			settingsRow(c, "窗口跟随终端配色", "从终端背景取色，调整侧栏和标签栏的色调", func() {
				if ui.Switch(c, &prefs.WindowFollows).A11yLabel("窗口跟随终端配色").Changed() {
					w.setTerminalAppearance(prefs, true)
				}
			})
		},
	)
}

func (w *Window) terminalSchemeGallery(c *ui.Context, dark bool) {
	prefs := w.terminalAppearance()
	active := prefs.scheme(dark)
	schemes := prefs.schemes()
	ui.Row(c, func() {
		ui.Text(c, "终端配色").Size(16).Weight(text.Medium).Layout(layout.Grow(1))
		if ui.Button(c, "导入…").Small().Disabled(w.manager == nil).Clicked() {
			w.pickTerminalScheme()
		}
		if ui.Button(c, "＋ 新建").Small().Clicked() {
			w.openSchemeEditor(active, true)
		}
	}, layout.Middle(), layout.Gap(8))
	if w.appearanceView.importError != "" {
		ui.Text(c, w.appearanceView.importError).Color(c.Theme.Error.Base).Size(12)
	}
	w.schemeSlots(c, schemes, prefs, dark)
	ui.Text(c, "已运行的 Claude、Codex 等程序需重开标签后适配新配色。").Size(11).Secondary()
	filter := w.appearanceView.filter
	if ui.RadioGroup(c, &filter, []ui.Option{{Label: "全部"}, {Label: "浅色", Value: "light"}, {Label: "深色", Value: "dark"}}).
		Buttons().Size(ui.Small).Changed() {
		w.appearanceView.filter = filter
	}
	ui.Row(c, func() {
		for _, scheme := range schemes {
			if filter == "light" && scheme.Dark || filter == "dark" && !scheme.Dark {
				continue
			}
			ui.Key(c, scheme.ID, func() {
				if w.terminalSchemeCard(c, scheme, active.ID == scheme.ID) {
					w.selectTerminalScheme(dark, scheme.ID)
				}
			})
		}
	}, layout.WrapItems(), layout.Gap(8), layout.MinW(0))
}

func (w *Window) schemeSlots(c *ui.Context, schemes []terminalScheme, prefs terminalAppearance, dark bool) {
	var options []ui.Option
	for _, scheme := range schemes {
		options = append(options, ui.Option{Label: scheme.Name, Value: scheme.ID})
	}
	slotRow := func(slot, label string, selected, isDark bool) func() {
		return func() {
			ui.Row(c, func() {
				button := ui.Button(c, label).Small().Text()
				if selected {
					button.Primary()
				}
				if button.Clicked() {
					w.appearanceView.slot = slot
					c.Invalidate()
				}
				id := prefs.scheme(isDark).ID
				if dismissibleSelect(c, func() *ui.SelectW {
					return ui.Select(c, &id, options).A11yLabel(label)
				}) {
					w.appearanceView.slot = slot
					w.selectTerminalScheme(isDark, id)
				}
			}, layout.Middle(), layout.Between(), layout.Gap(8))
		}
	}
	ui.Column(c, func() {
		if w.appearanceSetting != "dark" {
			slotRow("light", "浅色时", !dark, false)()
		}
		if w.appearanceSetting != "light" {
			slotRow("dark", "深色时", dark, true)()
		}
	}, layout.Gap(4))
}

func (w *Window) terminalSchemeCard(c *ui.Context, scheme terminalScheme, selected bool) bool {
	box := ui.Div(c, layout.W(120), layout.Shrink(0), layout.Pad(6), layout.Gap(5)).
		Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(6).
		Semantics(a11y.RoleButton, scheme.Name)
	if selected {
		box.Border(2, c.Theme.Primary.Base).A11yState(a11y.Selected)
	}
	action := box.Focusable(input.CursorPointer)
	if action.Hovered || action.FocusVisible {
		box.Border(1, c.Theme.FocusRing)
	}
	box.Body(func() {
		ui.Column(c, func() {
			ui.Text(c, "❯ printf").Size(12).Color(theme.Hex(scheme.Foreground))
			ui.Row(c, func() {
				for i := 1; i <= 6; i++ {
					ui.Div(c, layout.Size(9, 4)).Bg(theme.Hex(scheme.Palette[i])).Radius(1)
				}
			}, layout.Gap(3))
		}, layout.Pad(5), layout.Gap(3)).Bg(theme.Hex(scheme.Background)).Radius(4)
		ui.Text(c, scheme.Name).Size(12).NoWrap().Ellipsis()
	})
	if point, ok := c.ContextMenuFor(box.ID()); ok {
		items := []ui.MenuItem{{Key: "copy", Label: "复制并编辑"}}
		for _, item := range w.terminalAppearance().Custom {
			if item.ID == scheme.ID {
				items = append(items, ui.MenuItem{Key: "edit", Label: "编辑"})
				break
			}
		}
		contextMenuAt(c, box.ID(), point, items, func(key string) {
			w.openSchemeEditor(scheme, key == "copy")
		})
	}
	return action.Clicked
}

func terminalSchemePreview(c *ui.Context, scheme terminalScheme, threshold float64, cursor terminal.CursorShape) {
	colors := scheme.rendered(threshold)
	ui.Column(c, func() {
		ui.Text(c, ">_  zsh · ohtty").Code().Size(11).Color(colors.Foreground)
		ui.Text(c, "~/ohtty ❯ git status -s").Code().Size(13).Color(colors.Palette[4]).NoWrap().Ellipsis()
		ui.Text(c, " M  README.md").Code().Size(13).Color(colors.Palette[2])
		ui.Text(c, "??  settings.json").Code().Size(13).Color(colors.Palette[1])
		ui.Row(c, func() {
			ui.Text(c, "~/ohtty ❯").Code().Size(13).Color(colors.Foreground)
			ui.Column(c, func() {
				width, height := float32(7), float32(14)
				switch cursor {
				case terminal.CursorBar:
					width = 2
				case terminal.CursorUnderline:
					height = 2
				}
				ui.Div(c, layout.Size(width, height)).Bg(colors.Cursor)
			}, layout.Size(7, 14), layout.End())
		}, layout.Middle(), layout.Gap(5))
	}, layout.Pad(10), layout.Gap(5)).Bg(colors.Background).Radius(8).Border(1, c.Theme.BorderSecondary)
	for base := 0; base < 16; base += 8 {
		ui.Row(c, func() {
			for i := base; i < base+8; i++ {
				ui.Div(c, layout.H(12), layout.Grow(1), layout.MinW(0)).Bg(colors.Palette[i]).Radius(2)
			}
		}, layout.Gap(3))
	}
	ratio := theme.ContrastRatio(colors.Foreground, colors.Background)
	ui.Text(c, fmt.Sprintf("%s · 对比度 %.1f∶1", scheme.Name, ratio)).Size(11).Secondary().NoWrap().Ellipsis()
}

func (w *Window) terminalAppearanceControls(c *ui.Context) {
	prefs := w.terminalAppearance()
	family, cursor := prefs.FontFamily, string(prefs.Cursor)
	if cursor == "" {
		cursor = string(terminal.CursorBlock)
	}
	size := strconv.Itoa(w.terminalFontSize())
	contrast := strconv.FormatFloat(prefs.contrast(), 'f', -1, 64)
	ui.Text(c, "终端细节").Size(16).Weight(text.Medium)
	ui.Column(c, func() {
		ui.Text(c, "字体").Weight(text.Medium)
		fonts := []ui.Option{{Label: "系统等宽"}, {Label: "SF Mono", Value: "SF Mono"}, {Label: "Menlo", Value: "Menlo"},
			{Label: "Consolas", Value: "Consolas"}, {Label: "DejaVu Sans Mono", Value: "DejaVu Sans Mono"}}
		if dismissibleSelect(c, func() *ui.SelectW {
			return ui.Select(c, &family, fonts).A11yLabel("终端字体")
		}) {
			prefs.FontFamily = family
			w.setTerminalAppearance(prefs, false)
		}
		var sizes []ui.Option
		for n := 11; n <= 18; n++ {
			value := strconv.Itoa(n)
			sizes = append(sizes, ui.Option{Label: value + " px", Value: value})
		}
		if dismissibleSelect(c, func() *ui.SelectW {
			return ui.Select(c, &size, sizes).A11yLabel("终端字号")
		}) && w.manager != nil {
			w.manager.sidebar.TerminalFontSize, _ = strconv.Atoi(size)
			w.manager.scheduleSidebarWrite()
			w.manager.refreshAppearance(false)
		}
		ui.Text(c, "光标").Weight(text.Medium)
		if ui.RadioGroup(c, &cursor, []ui.Option{{Label: "方块", Value: "block"}, {Label: "竖线", Value: "bar"}, {Label: "下划线", Value: "underline"}}).
			Buttons().Size(ui.Small).Changed() {
			prefs.Cursor = terminal.CursorShape(cursor)
			w.setTerminalAppearance(prefs, false)
		}
		ui.Text(c, "最低对比度").Weight(text.Medium)
		if dismissibleSelect(c, func() *ui.SelectW {
			return ui.Select(c, &contrast, []ui.Option{{Label: "关", Value: "1"}, {Label: "3", Value: "3"}, {Label: "4.5", Value: "4.5"}, {Label: "7", Value: "7"}}).
				A11yLabel("最低对比度")
		}) {
			prefs.MinimumContrast, _ = strconv.ParseFloat(contrast, 64)
			w.setTerminalAppearance(prefs, false)
		}
		ui.Text(c, "适用于默认前景和 16 色 ANSI 配色").Secondary().Size(11)
	}, layout.Pad(10), layout.Gap(6)).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(8)
}
func (w *Window) appearanceSidebarSettings(c *ui.Context) {
	prefs := w.sidebarPreferences()
	mode, density, attentionCards := string(prefs.Mode), "standard", !prefs.PlainAttention
	if prefs.Compact {
		density = "compact"
	}
	settingsGroup(c, "侧栏",
		func() {
			settingsRow(c, "显示方式", "切换侧栏的紧凑列表或任务卡", func() {
				options := []ui.Option{{Label: "紧凑列表", Value: string(sidebarList)}, {Label: "卡片", Value: string(sidebarCards)}}
				if dismissibleSelect(c, func() *ui.SelectW {
					return ui.Select(c, &mode, options).A11yLabel("侧栏显示方式")
				}) {
					w.setSidebarMode(sidebarMode(mode))
				}
			})
		},
		func() {
			settingsRow(c, "会话密度", "调整会话与标签行高", func() {
				options := []ui.Option{{Label: "标准", Value: "standard"}, {Label: "紧凑", Value: "compact"}}
				if dismissibleSelect(c, func() *ui.SelectW {
					return ui.Select(c, &density, options).A11yLabel("侧栏会话密度")
				}) {
					w.setSidebarDensity(density == "compact")
				}
			})
		},
		func() {
			settingsRow(c, "待处理会话使用卡片", "在紧凑列表顶部显示提醒摘要", func() {
				if ui.Switch(c, &attentionCards).A11yLabel("待处理会话使用卡片").Changed() {
					w.setSidebarAttentionCards(attentionCards)
				}
			})
		},
	)
}
