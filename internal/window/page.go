package window

import (
	"fmt"
	"math"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/theme"
)

func (w *Window) page(c *ui.Context) {
	splitter := ui.Splitter(c).Lazy().Style(layout.Fill())
	splitter.Body(func() {
		sidebar := ui.SplitterPanel(c)
		if w.sidebarCollapsed {
			sidebar.Size(44).Resizable(false).Body(func() { w.compactSidebar(c) })
		} else {
			sidebar.Size(w.sidebarPixels()).Min(minSidebarWidth).Max(maxSidebarWidth).OnResize(w.setSidebarWidth).Body(func() { w.sidebar(c) })
		}
		ui.SplitterPanel(c).Min(500).Body(func() {
			ui.Column(c, func() {
				w.tabbar(c)
				session := w.state.Session(w.view.session)
				if session != nil {
					w.toolbar(c, session)
					if maximized := session.Pane(w.view.maximized); maximized != nil {
						w.pane(c, *maximized)
					} else {
						w.layout(c, session, session.Root)
					}
				} else {
					ui.Column(c, func() {
						if w.client != nil {
							label := "还没有会话"
							if len(w.state.Sessions) > 0 {
								label = "从侧栏打开会话"
							}
							ui.Text(c, label).Secondary()
							if ui.Button(c, "新建本机会话").Primary().Clicked() {
								w.openCreate()
							}
						} else {
							ui.Text(c, "后台服务 "+w.connection).Secondary()
						}
					}, layout.Fill(), layout.Center(), layout.Gap(12))
				}
				ui.Row(c, func() {
					if w.problem != "" {
						ui.Text(c, w.problem).Secondary().Ellipsis()
					}
					if w.client == nil && ui.Button(c, "重试连接").Small().Clicked() {
						select {
						case w.reconnect <- struct{}{}:
						default:
						}
					}
					w.statusBar(c)
				}, layout.H(30), layout.PadVH(0, 12), layout.Middle(), layout.Gap(12)).Bg(c.Theme.BgContainer)
			}, layout.Fill(), layout.MinW(0), layout.MinH(0)).Bg(c.Theme.BgLayout)
		})
	})
	w.createModal(c)
	w.settingsPage(c)
	w.closeSessionModal(c)
}

func (w *Window) toolbar(c *ui.Context, s *model.Session) {
	ui.Row(c, func() {
		location := w.sessionLocation(*s)
		ui.Row(c, func() {
			ui.Text(c, s.Name).Strong().NoWrap().Ellipsis().Layout(layout.MaxW(180), layout.MinW(0))
			ui.Text(c, location).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		}, layout.Fill(), layout.MinW(50), layout.Gap(8), layout.Middle())
		active := "terminal"
		ui.Tooltip(c, "文件与 Git 即将推出", func() {
			ui.Tabs(c, &active, []ui.TabItem{
				{Key: "terminal", Label: "终端"},
				{Key: "files", Label: "文件", Disabled: true},
				{Key: "git", Label: "Git", Disabled: true},
			}).Size(ui.Small).Show()
		})
	}, layout.PadVH(4, 12), layout.Gap(8), layout.Middle()).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary)
}

func (w *Window) splitButtons(c *ui.Context) {
	ui.Row(c, func() {
		disabled := w.client == nil || w.busy || w.view.maximized != "" || w.view.pane == ""
		toolButton(c, lucide.Columns2, "左右分", disabled, func() { w.split(model.Across) })
		toolButton(c, lucide.Rows2, "上下分", disabled, func() { w.split(model.Down) })
		if w.view.maximized == "" {
			toolButton(c, icon.Fullscreen, "最大化", false, w.view.toggleMax)
		} else {
			toolButton(c, icon.FullscreenExit, "还原", false, w.view.toggleMax)
		}
	}, layout.Gap(2), layout.Middle())
}

func (w *Window) layout(c *ui.Context, s *model.Session, n *model.Node) {
	if n.PaneID != "" {
		if pane := s.Pane(n.PaneID); pane != nil {
			w.pane(c, *pane)
		}
		return
	}
	ui.Key(c, fmt.Sprintf("%s-%.6f", n.ID, n.Ratio), func() {
		splitter := ui.Splitter(c).Lazy().Style(layout.Fill(), layout.MinH(0), layout.MinW(0))
		if n.Direction == model.Down {
			splitter.Orientation("vertical")
		}
		splitter.Body(func() {
			ui.SplitterPanel(c).DefaultPercent(float32(n.Ratio)).MinPercent(.1).MaxPercent(.9).Body(func() { w.layout(c, s, n.First) })
			ui.SplitterPanel(c).DefaultPercent(float32(1 - n.Ratio)).MinPercent(.1).MaxPercent(.9).Body(func() { w.layout(c, s, n.Second) })
		})
		_, dragEnded := splitter.DragEnded()
		if dragEnded || (splitter.Changed() && !splitter.Dragging()) {
			fractions := splitter.Sizes()
			if len(fractions) == 2 {
				ratio := math.Max(.1, math.Min(.9, float64(fractions[0])))
				if math.Abs(ratio-n.Ratio) > 0.000001 {
					w.call(ipc.Control{Op: "resizeSplit", SessionID: s.ID, NodeID: n.ID, Ratio: ratio}, nil)
				}
			}
		}
	})
}

func (w *Window) pane(c *ui.Context, pane model.Pane) {
	ui.Key(c, pane.ID, func() {
		border := c.Theme.BorderSecondary
		session := w.state.Session(w.view.session)
		if w.view.pane == pane.ID && session != nil && len(session.Panes) > 1 && w.view.maximized == "" {
			border = c.Theme.Primary.Base
		}
		ui.Column(c, func() {
			appearance := w.appearance(pane)
			header := c.Theme.BgLayout
			if appearance.waiting {
				header = c.Theme.Error.Bg
			}
			ui.Row(c, func() {
				appearance.marker(c)
				if ui.Button(c, pane.LastCommand).Small().A11yLabel("聚焦分屏 " + pane.LastCommand).Secondary().Clicked() {
					w.setPane(pane.ID)
				}
				appearance.badge(c)
				ui.Row(c, func() {}, layout.Grow(1))
				if ui.Button(c, "×").A11yLabel("关闭分屏 " + pane.LastCommand).Small().Disabled(w.client == nil || w.busy).Clicked() {
					w.closePane(pane.ID)
				}
			}, layout.H(30), layout.Gap(6), layout.PadVH(0, 8), layout.Middle()).Bg(header)
			if term := w.terms[pane.ID]; term != nil && pane.Status != model.Interrupted {
				ui.Column(c, func() {
					w.renderTerminal(c, pane.ID, term)
				}, layout.Fill(), layout.Pad(8), layout.MinH(0), layout.MinW(0)).Bg(c.ThemeFor(theme.CompTerminal).Components.Terminal.Background)
			} else {
				ui.Column(c, func() {
					ui.Text(c, pane.LastCommand).Strong().Ellipsis()
					ui.Text(c, appearance.label).Secondary()
					if pane.Status != model.Running && ui.Button(c, "在原目录重新启动").Disabled(w.client == nil || w.busy).Clicked() {
						w.restart(pane.ID)
					}
				}, layout.Fill(), layout.Center(), layout.Gap(8))
			}
			if pane.Status == model.Exited && w.terms[pane.ID] != nil {
				if ui.Button(c, "在原目录重新启动").Small().Disabled(w.client == nil || w.busy).Clicked() {
					w.restart(pane.ID)
				}
			}
		}, layout.Fill(), layout.MinW(0), layout.MinH(0)).PaintOver(func(l *paint.List, r geom.Rect) {
			l.Stroke(r, geom.Rad(0), 1, border)
		})
	})
}

func (w *Window) restart(id string) {
	w.call(ipc.Control{Op: "restartPane", SessionID: w.view.session, PaneID: id}, func(r ipc.Result) {
		w.removePane(r.PaneID)
		w.syncPanes()
		w.setPane(r.PaneID)
	})
}

func toolButton(c *ui.Context, glyph *icon.Icon, label string, disabled bool, action func()) {
	ui.Tooltip(c, label, func() {
		ui.Disabled(c, disabled, func() {
			if ui.IconButton(c, glyph, label).Size(28, 16).Clicked() {
				action()
			}
		})
	})
}

func (w *Window) statusBar(c *ui.Context) {
	count := 0
	if session := w.state.Session(w.view.session); session != nil {
		count = len(session.Panes)
	}
	ui.Text(c, fmt.Sprintf("%d 个分屏", count)).Size(c.Theme.FontSizeSM).Secondary()
	status := statusAppearance{}
	switch w.connection {
	case "运行中":
		status.tag = "success"
	case "连接中", "重连中":
		status.tag = "processing"
	case "连接失败", "启动失败", "版本不兼容":
		status.tag = "error"
	}
	ui.Row(c, func() {
		status.marker(c)
		ui.Text(c, "后台服务 "+w.connection).Size(c.Theme.FontSizeSM).Secondary()
	}, layout.Gap(6), layout.Middle())
	ui.Row(c, func() {}, layout.Fill())
	ui.Text(c, "关窗口不会结束会话").Size(c.Theme.FontSizeSM).Secondary().NoWrap()
}
