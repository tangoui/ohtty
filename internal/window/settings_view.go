package window

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/uihost"
)

type settingsSection struct {
	title string
	icon  *icon.Icon
}

var settingsSections = []settingsSection{
	{"通用", lucide.Settings2}, {"外观", lucide.Palette}, {"提醒", lucide.Bell},
	{"钩子", lucide.Code}, {"快捷键", lucide.Keyboard}, {"主机", lucide.Server}, {"关于", lucide.Info},
}

func (w *Window) openSettingsSection(section string) {
	if !w.settingsOpen {
		w.openSettings()
	}
	w.settingsSection = section
	w.invalidate()
}

func (w *Window) closeSettings() {
	w.flushSettingsSave()
	w.settingsOpen = false
	w.settingsSearch = ""
	w.focusPending = true
	w.invalidate()
}

func shortcutSettings(c *ui.Context) {
	type shortcut struct{ name, help, keys string }
	groups := []struct {
		name  string
		items []shortcut
	}{
		{"窗口与会话", []shortcut{
			{"新建会话", "以登录 shell 创建会话", "⌘ N"},
			{"新建窗口", "打开另一个 ohssh 窗口", "⌘ ⇧ N"},
			{"命令面板", "查找会话并执行命令", "⌘ K"},
			{"切换侧栏", "展开或收起会话列表", "⌘ B"},
			{"设置", "打开通用设置", "⌘ ,"},
			{"搜索设置", "聚焦设置页的搜索框", "⌘ F"},
		}},
		{"标签", []shortcut{
			{"新建标签页", "在当前会话中打开登录 shell", "⌘ T"},
			{"按位置切换标签", "打开当前会话的前九个标签之一", "⌘ 1–9"},
			{"向左切换标签", "向左循环切换", "⌘ ⇧ ["},
			{"向右切换标签", "向右循环切换", "⌘ ⇧ ]"},
			{"切换到此前使用的标签", "返回上一次选中的标签", "Ctrl Tab"},
			{"关闭标签", "关闭当前标签及其分屏", "⌘ ⇧ W"},
		}},
		{"分屏", []shortcut{
			{"左右分屏", "在当前会话中打开新分屏", "⌘ D"},
			{"上下分屏", "在当前会话中打开新分屏", "⌘ ⇧ D"},
			{"按位置聚焦", "聚焦前九个分屏之一", "⌘ ⌥ 1–9"},
			{"移动分屏焦点", "左右循环选择分屏", "⌘ ⌥ ←/→"},
			{"最大化或还原", "调整当前分屏的显示范围", "⌘ ⇧ ↵"},
			{"关闭分屏", "关闭当前分屏", "⌘ W"},
		}},
		{"视图", []shortcut{
			{"打开文件", "新建文件标签页", "⌘ ⇧ E"},
			{"打开 Git", "打开当前目录所在仓库", "⌘ ⇧ G"},
			{"查找终端输出", "搜索当前分屏的输出与滚动历史", "⌘ F"},
		}},
		{"文件", []shortcut{
			{"展开或折叠目录", "文件树中操作当前目录", "←/→"},
			{"打开文件或切换目录", "在文件树中使用", "Space"},
			{"重命名", "编辑文件树中选中项的名称", "↵"},
			{"复制绝对路径", "复制文件树中选中项的路径", "⌘ ⌥ C"},
			{"复制相对路径", "以文件树的根目录为准", "⌘ ⌥ ⇧ C"},
			{"在文件夹中查找", "搜索所选文件夹内的文件内容", "⌘ ⇧ F"},
			{"移到废纸篓", "删除前需要确认", "⌘ ⌫"},
			{"打开文件操作菜单", "在文件树或 Git 文件列表中使用", "⇧ F10"},
			{"放大图片预览", "放大当前图片", "⌘ +"},
			{"缩小图片预览", "缩小当前图片", "⌘ −"},
		}},
	}
	for _, group := range groups {
		rows := make([]func(), 0, len(group.items))
		for _, item := range group.items {
			rows = append(rows, func() {
				settingsRow(c, item.name, item.help, func() {
					ui.Row(c, func() {
						for _, key := range strings.Fields(item.keys) {
							ui.Kbd(c, key)
						}
					}, layout.Gap(4), layout.Middle())
				})
			})
		}
		settingsGroup(c, group.name, rows...)
	}
}

func (w *Window) settingsWorkspace(c *ui.Context) {
	if w.settingsNavWidth == 0 {
		w.settingsNavWidth = 240
	}
	ui.Splitter(c).Lazy().Style(layout.Fill()).Body(func() {
		ui.SplitterPanel(c).Size(w.settingsNavWidth).Min(200).Max(320).
			OnResize(func(width float32) { w.settingsNavWidth = width }).Body(func() {
			ui.Column(c, func() {
				ui.Row(c, func() {}, layout.H(workspaceTitleHeight))
				if ui.Button(c, "返回应用").Icon(lucide.ArrowLeft).Text().Small().Clicked() {
					w.closeSettings()
				}
				search := ui.Input(c, &w.settingsSearch).Prefix(lucide.Search).SuffixText("⌘F").
					Placeholder("搜索设置").A11yLabel("搜索设置")
				search.Changed()
				if w.settingsSearchFocus {
					search.Focus()
					w.settingsSearchFocus = false
				}
				ui.Text(c, "应用设置").Size(c.Theme.FontSizeSM).Secondary().
					Layout(layout.Margin(geom.Insets{Left: 8, Top: 12, Bottom: 3}))
				for _, section := range settingsSections {
					if query := strings.TrimSpace(w.settingsSearch); query != "" && !strings.Contains(section.title, query) {
						continue
					}
					button := ui.Row(c, func() {
						ui.Icon(c, section.icon).Size(16).Color(c.Theme.TextSecondary)
						ui.Text(c, section.title).NoWrap()
					}, layout.H(34), layout.PadVH(0, 8), layout.Gap(8), layout.Middle()).
						Radius(c.Theme.RadiusSM).Semantics(a11y.RoleButton, "设置 "+section.title)
					action := button.Focusable(input.CursorPointer)
					if section.title == w.settingsSection {
						button.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
					} else if action.Hovered {
						button.Bg(c.Theme.ItemHoverBg)
					}
					if action.FocusVisible {
						button.Border(1, c.Theme.FocusRing)
					}
					if action.Clicked {
						w.settingsSection = section.title
						w.settingsSearch = ""
						c.Invalidate()
					}
				}
			}, layout.Fill(), layout.PadVH(0, 12), layout.Gap(5))
		})
		ui.SplitterPanel(c).Min(480).Body(func() {
			ui.Column(c, func() {
				ui.Row(c, func() {
					ui.Text(c, "设置 / "+w.settingsSection).Size(c.Theme.FontSizeSM).Secondary()
				}, layout.H(42), layout.Middle(), layout.PadVH(0, 22))
				ui.Scroll(c, func() {
					ui.Row(c, func() {
						ui.Column(c, func() {
							w.settingsContent(c)
							if w.settingsError != "" {
								ui.Text(c, w.settingsError).Secondary()
							}
						}, layout.Fill(), layout.MaxW(760), layout.MinW(0), layout.Gap(18))
					}, layout.Fill(), layout.Center(), layout.PadVH(18, 22))
				}, layout.Fill(), layout.MinH(0), layout.MinW(0))
			}, layout.Fill(), layout.MinW(0), layout.MinH(0), layout.Margin(geom.Insets{Top: 8, Right: 8, Bottom: 8})).
				Bg(workspaceCard(c.Theme)).Border(1, c.Theme.BorderSecondary).Radius(10).Clip()
		})
	})
	w.queueSettingsSave()
}

func (w *Window) queueSettingsSave() {
	next := w.state.Settings
	next.DefaultDir = strings.TrimSpace(w.defaultDir)
	next.StartAtLogin = w.startAtLogin
	next.Notifications = w.notificationSettings
	next.DisableHistory = !w.saveTerminalHistory
	next.RestoreCommands = w.restoreCommands
	next.ExcludeRestore = nil
	for value := range strings.SplitSeq(w.restoreExclusions, ",") {
		if value = strings.TrimSpace(value); value != "" {
			next.ExcludeRestore = append(next.ExcludeRestore, value)
		}
	}
	next = (model.State{Settings: next}).Clone().Settings
	if reflect.DeepEqual(next, w.settingsLastEdit) {
		return
	}
	w.settingsLastEdit = next
	w.settingsPending = &next
	if w.settingsSaveTimer != nil {
		w.settingsSaveTimer.Stop()
	}
	if w.ctx != nil {
		w.settingsSaveTimer = time.AfterFunc(250*time.Millisecond, func() { w.post(w.flushSettingsSave) })
	}
}

func (w *Window) flushSettingsSave() {
	if w.settingsSaving || w.settingsPending == nil {
		return
	}
	if w.client == nil {
		w.settingsError = "后台服务断开，无法保存设置"
		return
	}
	settings, remote := *w.settingsPending, w.client
	w.settingsPending, w.settingsSaving = nil, true
	revision := w.state.Revision
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, ipc.Control{Op: "settings", Revision: &revision, Settings: settings}, &result)
		w.post(func() {
			w.settingsSaving = false
			if err != nil {
				w.settingsError = "保存设置失败 · " + err.Error()
			} else {
				w.settingsError = ""
				if result.State != nil && w.client == remote {
					w.update(*result.State)
				}
			}
			w.flushSettingsSave()
		})
	}()
}

func settingsGroup(c *ui.Context, title string, rows ...func()) {
	ui.Column(c, func() {
		ui.Text(c, title).Size(16).Weight(text.Medium)
		ui.Column(c, func() {
			for i, row := range rows {
				if i != 0 {
					ui.Row(c, func() {}, layout.H(1)).Bg(c.Theme.BorderSecondary)
				}
				row()
			}
		}, layout.Fill()).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(9).Clip()
	}, layout.Gap(8))
}

func settingsRow(c *ui.Context, title, help string, control func()) {
	ui.Row(c, func() {
		ui.Column(c, func() {
			ui.Text(c, title).Weight(text.Medium)
			ui.Text(c, help).Size(c.Theme.FontSizeSM).Secondary()
		}, layout.Grow(1), layout.MinW(0), layout.Gap(3))
		control()
	}, layout.MinH(56), layout.PadVH(9, 16), layout.Middle(), layout.Gap(12))
}

func (w *Window) settingsContent(c *ui.Context) {
	switch w.settingsSection {
	case "外观":
		w.appearanceSettings(c)
	case "提醒":
		w.alertSettings(c)
	case "钩子":
		w.hookSettings(c)
	case "快捷键":
		shortcutSettings(c)
	case "主机":
		w.sshHostSettings(c)
		settingsGroup(c, "会话主机",
			func() {
				settingsRow(c, "本机", "会话和终端运行在此设备的后台服务中", func() { ui.Tag(c, w.connection).Color("outline") })
			},
		)
	case "关于":
		settingsGroup(c, "ohssh",
			func() {
				settingsRow(c, "项目文档", "查看使用说明与源代码", func() {
					if ui.Button(c, "GitHub ↗").Small().Text().Clicked() {
						w.openProjectPage("")
					}
				})
			},
		)
	default:
		settingsGroup(c, "启动与目录",
			func() {
				settingsRow(c, "登录时启动", "登录 macOS 后自动启动后台服务", func() {
					ui.Switch(c, &w.startAtLogin).A11yLabel("登录时启动").Disabled(runtime.GOOS != "darwin").Changed()
				})
			},
			func() {
				settingsRow(c, "默认工作目录", "没有活动会话时用于新建会话", func() {
					ui.Input(c, &w.defaultDir).A11yLabel("新建会话的默认目录").Placeholder("主目录").
						Layout(layout.W(180), layout.MinW(80)).Changed()
				})
			},
		)
		w.terminalRecoverySettings(c)
	}
}

func (w *Window) terminalRecoverySettings(c *ui.Context) {
	settingsGroup(c, "终端恢复",
		func() {
			settingsRow(c, "保存终端历史", "将终端画面与滚动历史保存在当前数据目录。关闭时清除已保存的画面。", func() {
				ui.Switch(c, &w.saveTerminalHistory).A11yLabel("保存终端历史").Changed()
			})
		},
		func() {
			settingsRow(c, "已保存的终端历史", w.terminalHistoryMessage, func() {
				if ui.Button(c, "清除已保存的历史").Small().Danger().Disabled(w.client == nil).Clicked() {
					w.clearTerminalHistory = true
				}
			})
		},
		func() {
			settingsRow(c, "恢复前台命令", "选择自动运行的命令。询问模式下，Agent 的续接命令也会留在提示符。", func() {
				labels := map[string]string{"": "只恢复 Shell 和 Agent", "all": "全部自动", "ask": "询问"}
				items := []ui.MenuItem{{Key: "agents", Label: labels[""]}, {Key: "all", Label: labels["all"]}, {Key: "ask", Label: labels["ask"]}}
				choice := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Body(func() {
					ui.Button(c, labels[w.restoreCommands]).Small().A11yLabel("恢复前台命令")
				}).Clicked()
				if choice == "agents" {
					w.restoreCommands = ""
				} else if choice != "" {
					w.restoreCommands = choice
				}
			})
		},
		func() {
			settingsRow(c, "不自动重跑", "用逗号分隔命令或命令前缀。", func() {
				ui.Input(c, &w.restoreExclusions).A11yLabel("不自动重跑").Layout(layout.W(180), layout.MinW(80)).Changed()
			})
		},
	)
	dialog := ui.Modal(c, &w.clearTerminalHistory, "清除已保存的终端历史？").OkText("清除历史").CancelText("取消").Danger()
	dialog.Body(func() { ui.Text(c, "已落盘的画面和滚动历史会被删除。") })
	if dialog.Ok() {
		w.clearTerminalHistory = false
		if remote := w.client; remote != nil {
			go func() {
				ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
				defer cancel()
				err := remote.Call(ctx, ipc.Control{Op: "clearHistory"}, nil)
				w.post(func() {
					w.terminalHistoryMessage = "已清除"
					if err != nil {
						w.terminalHistoryMessage = err.Error()
					}
				})
			}()
		}
		c.Invalidate()
	}
}

func (w *Window) appearanceSettings(c *ui.Context) {
	appearance := w.appearanceSetting
	size := strconv.Itoa(w.terminalFontSize())
	settingsGroup(c, "主题与终端",
		func() {
			settingsRow(c, "颜色主题", "设置窗口的浅色和深色外观", func() {
				if ui.Select(c, &appearance, []ui.Option{{Label: "跟随系统", Value: ""}, {Label: "浅色", Value: "light"}, {Label: "深色", Value: "dark"}}).
					A11yLabel("颜色主题").Changed() {
					w.setAppearance(appearance)
				}
			})
		},
		func() {
			settingsRow(c, "终端字号", "调整终端等宽文本的大小", func() {
				var options []ui.Option
				for _, value := range []string{"11", "12", "13", "14", "16", "18"} {
					options = append(options, ui.Option{Label: value + " px", Value: value})
				}
				if ui.Select(c, &size, options).A11yLabel("终端字号").Changed() && w.manager != nil {
					w.manager.sidebar.TerminalFontSize, _ = strconv.Atoi(size)
					w.persistSidebar()
				}
			})
		},
	)
	prefs := w.sidebarPreferences()
	mode, density, attentionCards := string(prefs.Mode), "standard", !prefs.PlainAttention
	if prefs.Compact {
		density = "compact"
	}
	settingsGroup(c, "侧栏",
		func() {
			settingsRow(c, "显示方式", "切换侧栏的紧凑列表或任务卡", func() {
				options := []ui.Option{{Label: "紧凑列表", Value: string(sidebarList)}, {Label: "卡片", Value: string(sidebarCards)}}
				if ui.Select(c, &mode, options).A11yLabel("侧栏显示方式").Changed() {
					w.setSidebarMode(sidebarMode(mode))
				}
			})
		},
		func() {
			settingsRow(c, "会话密度", "调整会话与标签行高", func() {
				options := []ui.Option{{Label: "标准", Value: "standard"}, {Label: "紧凑", Value: "compact"}}
				if ui.Select(c, &density, options).A11yLabel("侧栏会话密度").Changed() {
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

func (w *Window) setAppearance(appearance string) {
	if w.manager == nil {
		return
	}
	w.appearanceSetting = appearance
	w.manager.sidebar.Appearance = appearance
	w.persistSidebar()
	w.manager.app.Post(func() {
		if appearance == "" {
			uihost.FollowSystemTheme(w.runner, true)
			return
		}
		uihost.FollowSystemTheme(w.runner, false)
		th := workspaceTheme(appearance == "dark", nil)
		tuneWindowTheme(th)
		w.runner.SetTheme(th)
	})
}

func (w *Window) terminalFontSize() int {
	if w.manager != nil && w.manager.sidebar.TerminalFontSize >= 11 && w.manager.sidebar.TerminalFontSize <= 18 {
		return w.manager.sidebar.TerminalFontSize
	}
	return 13
}

func (w *Window) alertSettings(c *ui.Context) {
	settings := &w.notificationSettings
	enabled, sound := !settings.Disabled, !settings.Silent
	settingsGroup(c, "系统通知",
		func() {
			settingsRow(c, "系统通知", "在系统通知中心显示后台提醒", func() {
				if ui.Switch(c, &enabled).A11yLabel("系统通知").Changed() {
					settings.Disabled = !enabled
				}
			})
		},
		func() {
			settingsRow(c, "通知声音", "提醒送达时播放声音", func() {
				if ui.Switch(c, &sound).A11yLabel("通知声音").Changed() {
					settings.Silent = !sound
				}
			})
		},
		func() {
			settingsRow(c, "系统权限", "允许 ohssh 发送系统通知", func() {
				if ui.Button(c, "开启系统通知权限").Small().Text().Disabled(w.manager == nil || w.manager.requestPermission == nil).Clicked() {
					go w.manager.requestPermission()
				}
			})
		},
	)
	var reasons []func()
	for _, reason := range []model.Reason{model.Approval, model.Answer, model.Inferred, model.Failure, model.Done} {
		reasons = append(reasons, func() {
			settingsRow(c, reason.Label(), "为此类事件发送系统通知", func() {
				on := !settings.DisabledReasons[reason]
				if ui.Switch(c, &on).A11yLabel(reason.Label()).Small().Changed() {
					if settings.DisabledReasons == nil {
						settings.DisabledReasons = make(map[model.Reason]bool)
					}
					settings.DisabledReasons[reason] = !on
				}
			})
		})
	}
	for _, session := range w.state.Sessions {
		reasons = append(reasons, func() {
			settingsRow(c, session.Name, "静音此会话的通知", func() {
				muted := settings.MutedSessions[session.ID]
				if ui.Switch(c, &muted).A11yLabel("静音 · " + session.Name).Small().Changed() {
					if settings.MutedSessions == nil {
						settings.MutedSessions = make(map[string]bool)
					}
					settings.MutedSessions[session.ID] = muted
				}
			})
		})
	}
	settingsGroup(c, "提醒事件与静音", reasons...)
	settingsGroup(c, "等待时间",
		func() {
			settingsRow(c, "命令时长", "决定命令完成或失败时何时发送提醒", func() {
				ui.Row(c, func() {
					durationInput(c, "成功命令（秒）", &settings.CompletionSeconds, 10)
					durationInput(c, "失败命令（秒）", &settings.FailureSeconds, 3)
					durationInput(c, "Codex 静止（秒）", &settings.IdleSeconds, 3)
				}, layout.Gap(8))
			})
		},
	)
}

func (w *Window) hookSettings(c *ui.Context) {
	settingsGroup(c, "Agent 钩子",
		func() {
			settingsRow(c, "Claude 与 Codex", "预览钩子修改，安装后在 Codex /hooks 中信任 ohssh 命令", func() {
				if ui.Button(c, "预览安装钩子").Small().Text().Clicked() {
					w.previewHooks(false)
				}
				if ui.Button(c, "预览撤销钩子").Small().Text().Clicked() {
					w.previewHooks(true)
				}
			})
		},
		func() {
			settingsRow(c, "钩子健康", "检查通知入口和原有通知命令", func() {
				if ui.Button(c, "检查钩子健康").Small().Text().Clicked() {
					w.checkHookHealth()
				}
			})
		},
		func() {
			settingsRow(c, "Codex 审批提示", "多个匹配词以 | 分隔", func() {
				patterns := strings.Join(w.notificationSettings.ApprovalPatterns, " | ")
				if ui.Input(c, &patterns).A11yLabel("Codex 审批匹配").Layout(layout.W(230)).Changed() {
					var items []string
					for part := range strings.SplitSeq(patterns, "|") {
						if part = strings.TrimSpace(part); part != "" {
							items = append(items, part)
						}
					}
					w.notificationSettings.ApprovalPatterns = items
				}
			})
		},
	)
}

func (w *Window) openProjectPage(suffix string) {
	if w.manager != nil {
		w.manager.app.Post(func() {
			if err := shell.OpenURL(w.manager.app, "https://github.com/tangoui/ohssh"+suffix); err != nil {
				w.problem = fmt.Sprint(err)
				w.invalidate()
			}
		})
	}
}

func (w *Window) settingsMenu(c *ui.Context) {
	items := []ui.MenuItem{
		{Key: "settings", Label: "设置", Icon: lucide.Settings, Shortcut: "⌘,"},
		{Key: "shortcuts", Label: "键盘快捷键", Icon: lucide.Keyboard},
		{Key: "health", Label: "钩子健康检查", Icon: lucide.Activity},
		{Divider: true},
		{Key: "updates", Label: "检查更新", Icon: lucide.Download, Shortcut: "↗"},
		{Key: "docs", Label: "文档", Icon: lucide.BookOpen, Shortcut: "↗"},
		{Key: "github", Label: "GitHub", Icon: lucide.GitBranch, Shortcut: "↗"},
		{Key: "feedback", Label: "反馈", Icon: lucide.MessageSquare, Shortcut: "↗"},
		{Divider: true},
		{Key: "quit", Label: "退出后台服务", Icon: lucide.Power, Danger: true, Disabled: w.client == nil},
	}
	menu := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Placement(ui.TopStart).Body(func() {
		ui.Tooltip(c, "设置菜单", func() {
			ui.IconButton(c, lucide.Settings, "设置菜单").Size(28, 16)
		}).Placement("right").Arrow(true)
	})
	switch menu.Clicked() {
	case "settings":
		w.openSettingsSection("通用")
	case "shortcuts":
		w.openSettingsSection("快捷键")
	case "health":
		w.openSettingsSection("钩子")
		w.checkHookHealth()
	case "updates":
		w.openProjectPage("/releases/latest")
	case "docs":
		w.openProjectPage("/blob/main/README.zh-CN.md")
	case "github":
		w.openProjectPage("")
	case "feedback":
		w.openProjectPage("/issues/new")
	case "quit":
		w.confirmDaemonQuit = true
	}
}

func (w *Window) daemonQuitDialog(c *ui.Context) {
	dialog := ui.Modal(c, &w.confirmDaemonQuit, "退出后台服务？").OkText("退出后台服务").CancelText("取消")
	dialog.Body(func() { ui.Text(c, "运行中的终端继续运行。后台重新启动后会自动接回。") })
	if !dialog.Ok() || w.client == nil {
		return
	}
	remote := w.client
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
		defer cancel()
		if err := remote.Call(ctx, ipc.Control{Op: "shutdown"}, nil); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			w.post(func() { w.problem = err.Error() })
		}
	}()
}
