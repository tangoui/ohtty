package window

import (
	"crypto/rand"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

func (w *Window) chatPage(c *ui.Context, tab model.Tab) {
	conversation, exists := w.state.Conversations[tab.ConversationID]
	if !exists {
		ui.Text(c, "聊天已关闭").Secondary()
		return
	}
	view := w.chatView(conversation.ID)
	w.fetchChat(conversation, view)
	provider, _ := agent.Lookup(conversation.Key.AgentID)
	ui.Key(c, "chat-"+conversation.ID, func() {
		ui.Column(c, func() {
			if conversation.Owner.Surface == "terminal" {
				w.chatTerminalBanner(c, conversation)
			} else {
				w.chatHeader(c, tab, conversation, view, provider)
			}
			w.chatTimeline(c, conversation, view, provider)
			chatColumn(c, func() {
				w.chatFooter(c, conversation, view, provider)
			})
		}, layout.Fill(), layout.MinW(0), layout.MinH(0))
	})
}

func chatColumn(c *ui.Context, body func()) {
	ui.Row(c, func() {
		ui.Column(c, body, layout.Grow(1), layout.MaxW(640), layout.MinW(0), layout.Gap(8))
	}, layout.Center(), layout.PadVH(0, 20))
}

func (w *Window) chatHeader(c *ui.Context, tab model.Tab, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	location := homePath(w.home, conversation.CWD)
	meta := compactDirectoryLabel(location) + " · " + chatModelLabel(view.model) + " · 当前 CLI 登录"
	ui.Row(c, func() {
		pickerIcon(c, agentPickerRow{key: string(provider.ID), label: provider.Name})
		if view.title == "" && conversation.Title == "" && len(view.rows) == 0 {
			switch choice := chatDropdown(c, provider.Name, []ui.MenuItem{
				{Key: "claude", Label: "Claude Code", Disabled: provider.ID == "claude"},
				{Key: "codex", Label: "Codex", Disabled: provider.ID == "codex"},
			}); choice {
			case "claude", "codex":
				w.openChatContext(agent.ID(choice), "", conversation.CWD, view.draft, view.context)
			}
		} else {
			ui.Text(c, provider.Name).Weight(text.Semibold).NoWrap()
		}
		ui.Tooltip(c, location, func() {
			ui.Text(c, meta).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		})
		blocked := conversation.Owner.Surface != "chat" || conversation.Key.NativeID == "" || conversation.PendingHandoff.ID != "" ||
			view.sending || view.host != nil && (view.host.Working || len(view.host.Pending) > 0)
		if ui.Button(c, "在终端中继续").Icon(lucide.Terminal).Small().Disabled(blocked).Clicked() {
			w.continueChatInTerminal(view, conversation, tab.ID)
		}
		options := []ui.MenuItem{
			{Key: "fork", Label: "派生会话", Icon: lucide.GitFork, Disabled: blocked},
			{Key: "context", Label: "用上下文新建", Icon: lucide.MessageCircle, Disabled: len(view.rows) == 0},
			{Key: "id", Label: "复制对话 ID", Icon: lucide.Copy, Disabled: conversation.Key.NativeID == ""},
			{Divider: true},
			{Key: "close", Label: "关闭聊天标签", Icon: lucide.X},
		}
		switch ui.Dropdown(c, options).Trigger(ui.TriggerClick).Body(func() {
			ui.Icon(c, lucide.Ellipsis).Size(16).Color(c.Theme.TextSecondary)
		}).Clicked() {
		case "fork":
			w.forkFromChat(view, conversation, provider.ID != "codex" || view.host == nil)
		case "context":
			w.openChatContext(provider.ID, "", conversation.CWD, "", chatForkDraft(view))
		case "id":
			w.manager.app.Post(func() {
				if err := clipboard.WriteText(w.manager.app, conversation.Key.NativeID); err != nil {
					view.problem = err.Error()
					w.invalidate()
				}
			})
		case "close":
			w.closeTab(tab.ID)
		}
	}, layout.H(44), layout.Middle(), layout.Gap(9), layout.PadVH(0, 14))
	pickerDivider(c)
}

func (w *Window) chatTimeline(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	rows := view.rows
	if conversation.Owner.Surface == "terminal" && len(view.terminalHistory) > 0 {
		rows = view.terminalHistory
	}
	if len(rows) == 0 && conversation.Owner.Surface == "terminal" {
		if conversation.Key.NativeID != "" {
			message := "正在读取终端对话历史…"
			if view.terminalHistoryLoaded {
				message = "原对话暂无已保存的消息"
			}
			if view.terminalHistoryProblem != "" {
				message = view.terminalHistoryProblem
			}
			ui.Row(c, func() { ui.Text(c, message).Secondary() }, layout.Center(), layout.PadVH(20, 14))
		}
		ui.Column(c, func() {}, layout.Grow(1), layout.MinH(0))
		return
	}
	if len(rows) == 0 && (view.host == nil || len(view.host.Pending) == 0) {
		ui.Column(c, func() {
			ui.Scroll(c, func() {
				chatColumn(c, func() { w.chatWelcome(c, conversation, view, provider) })
			}, layout.MaxH(max(120, c.Size().H-228)), layout.MinH(0))
		}, layout.Grow(1), layout.MinH(0), layout.Center())
		return
	}
	scroll := ui.Scroll(c, func() {
		ui.Column(c, func() {
			chatColumn(c, func() {
				for _, event := range rows {
					ui.Key(c, "chat-event-"+event.ID, func() { chatMessage(c, view, event) })
				}
				if view.host != nil {
					for _, event := range view.host.Pending {
						ui.Key(c, "chat-request-"+event.Request, func() { w.renderChatRequest(c, view, conversation, event) })
					}
				}
			})
		}, layout.PadVH(16, 0))
	}, layout.Grow(1), layout.MinH(0))
	_, offset := scroll.Offset()
	_, bottom := scroll.MaxOffset()
	if bottom-offset > 12 {
		chatColumn(c, func() {
			ui.Row(c, func() {
				if ui.Button(c, "回到最新").Small().Text().Clicked() {
					scroll.ScrollTo(0, bottom)
				}
			}, layout.End())
		})
	}
}

func chatMessage(c *ui.Context, view *chatView, event agent.ChatEvent) {
	switch {
	case event.Kind == "tool":
		title, _, _ := strings.Cut(event.Text, "\n")
		ui.Column(c, func() {
			row := ui.Row(c, func() {
				ui.Icon(c, lucide.Terminal).Size(14).Color(c.Theme.TextSecondary)
				ui.Text(c, model.SafeSummary(title)).Size(12.5).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
				chevron := lucide.ChevronRight
				if view.expandedTools[event.ID] {
					chevron = lucide.ChevronDown
				}
				ui.Icon(c, chevron).Size(14).Color(c.Theme.TextSecondary)
			}, layout.H(32), layout.Middle(), layout.Gap(8), layout.PadVH(0, 10)).
				Semantics(a11y.RoleButton, "工具调用 · "+model.SafeSummary(title))
			if row.Focusable(input.CursorPointer).Clicked {
				view.expandedTools[event.ID] = !view.expandedTools[event.ID]
				c.Invalidate()
			}
			if view.expandedTools[event.ID] {
				pickerDivider(c)
				ui.Column(c, func() {
					ui.RichText(c, ui.Span{Text: event.Text, Mono: true}).Size(12).Pre()
					if event.ExitCode != nil {
						ui.Text(c, "退出码 "+strconv.Itoa(*event.ExitCode)).Size(12).Secondary()
					}
					if event.Detail != "" {
						ui.RichText(c, ui.Span{Text: event.Detail, Mono: true}).Size(12).Pre()
					}
				}, layout.PadVH(8, 10), layout.Gap(6))
			}
		}).Border(1, c.Theme.BorderSecondary).Radius(9).Clip()
	case event.Role == "user":
		ui.Row(c, func() {
			ui.Column(c, func() {
				if message := strings.TrimSpace(event.Text); message != "" {
					ui.Text(c, message)
				}
				if event.Context != "" {
					chatContextPreview(c, event.Context, view.expandedTools[event.ID], func() {
						view.expandedTools[event.ID] = !view.expandedTools[event.ID]
					})
				}
			}, layout.MaxW(500), layout.MinW(0), layout.Gap(6), layout.PadVH(8, 12)).
				Bg(c.Theme.ItemHoverBg).Radius(12)
		}, layout.End())
	case event.Role == "assistant":
		if content := strings.TrimSpace(event.Text); content != "" {
			ui.Markdown(c, content).ReadOnlyTasks(true)
		}
	case event.Text != "":
		ui.Text(c, event.Text).Size(12).Secondary()
	}
}

func (w *Window) chatWelcome(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	ui.Column(c, func() {
		badge := agentPickerRow{key: string(provider.ID), label: provider.Name}
		pickerIconSized(c, badge, 44, 24)
		ui.Text(c, "和 "+provider.Name+" 开始对话").Size(20).Weight(text.Semibold)
		location := homePath(w.home, conversation.CWD)
		ui.Tooltip(c, location, func() {
			ui.Text(c, compactDirectoryLabel(location)+" · "+chatModelLabel(view.model)).Size(12).Secondary().NoWrap().Ellipsis()
		})
	}, layout.Middle(), layout.Gap(8), layout.PadVH(0, 10))
	if conversation.Owner.Surface != "chat" {
		return
	}
	if provider.ID == "claude" && !conversation.Trusted && conversation.Key.NativeID == "" {
		ui.Row(c, func() {
			ui.Text(c, "允许 Claude Code 在这个目录运行后即可发送。").Size(12).Secondary().Layout(layout.Grow(1), layout.MinW(0))
			if ui.Button(c, "信任目录并启动").Small().Disabled(view.sending).Clicked() {
				w.operateChat(view, conversation, "chatWake", ipc.ChatRequest{Trusted: true}, nil)
			}
		}, layout.Middle(), layout.Gap(6))
	}
	suggestions := []struct{ title, detail, draft string }{
		{"解释这个目录", "看看结构和关键文件", "解释这个目录的结构和关键文件。"},
		{"接着终端里的任务", "引用当前会话的终端输出", "根据附带的终端输出，帮我继续当前任务。"},
		{"帮我修一个报错", "粘贴错误信息或截图", "帮我分析并修复这个报错："},
		{"写个脚本", "说明目标，先拟方案", "先帮我拟一个脚本方案。它需要做到："},
	}
	for start := 0; start < len(suggestions); start += 2 {
		ui.Row(c, func() {
			for _, suggestion := range suggestions[start : start+2] {
				card := ui.Column(c, func() {
					ui.Text(c, suggestion.title).Weight(text.Medium).NoWrap().Ellipsis()
					ui.Text(c, suggestion.detail).Size(12).Secondary().NoWrap().Ellipsis()
				}, layout.Grow(1), layout.MinW(0), layout.Gap(3), layout.PadVH(8, 10)).
					Border(1, c.Theme.BorderSecondary).Radius(8).Semantics(a11y.RoleButton, suggestion.title)
				action := card.Focusable(input.CursorPointer)
				if action.Hovered {
					card.Bg(c.Theme.ItemHoverBg)
				}
				if action.Clicked {
					if view.draft == "" {
						view.draft = suggestion.draft
					}
					if suggestion.title == "接着终端里的任务" {
						w.attachChatTerminal(conversation, view)
					}
					view.focusComposer = true
					w.scheduleChatDraft(conversation, view)
					c.Invalidate()
				}
			}
		}, layout.Gap(8))
	}
}

func (w *Window) attachChatTerminal(conversation model.Conversation, view *chatView) {
	id := w.recentTerminalPane()
	session := w.state.Session(w.view.session)
	if session != nil {
		if source := session.TabForPane(id); source != nil {
			if quoted, ok := w.terminalContextQuote(id, w.tabTitle(*session, *source), ""); ok {
				w.addChatContext(conversation, view, quoted)
				return
			}
		}
	}
	view.problem = "当前会话没有可引用的终端输出"
}

func chatModelLabel(modelName string) string {
	if modelName == "" {
		return "CLI 默认模型"
	}
	return modelName
}

func compactDirectoryLabel(location string) string {
	runes := []rune(location)
	const limit = 38
	if len(runes) <= limit {
		return location
	}
	return string(runes[:13]) + "…" + string(runes[len(runes)-(limit-14):])
}

func (w *Window) chatFooter(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	if message := view.problem; message != "" {
		ui.Text(c, message).Size(12).Secondary()
	}
	if pending := conversation.PendingHandoff; pending.ID != "" {
		ui.Text(c, "切换状态 · "+pending.Stage+" "+pending.Problem).Size(12).Secondary()
	}
	if conversation.Owner.Surface != "chat" {
		view.composerFocused = false
		return
	}
	if view.host == nil && !view.loading && conversation.Key.NativeID != "" {
		if ui.Button(c, "恢复聊天").Small().Disabled(view.sending).Clicked() {
			w.operateChat(view, conversation, "chatWake", ipc.ChatRequest{}, nil)
		}
	}
	if view.host != nil && view.host.Failure != "" {
		ui.Text(c, view.host.Failure).Size(12).Secondary()
	}
	if view.notice != "" {
		ui.Column(c, func() {
			ui.Row(c, func() {
				ui.Icon(c, lucide.Info).Size(14).Color(c.Theme.TextSecondary)
				ui.Text(c, view.notice).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
				if view.noticeDetail != "" {
					label := "查看"
					if view.noticeOpen {
						label = "收起"
					}
					if ui.Button(c, label).Small().Text().Clicked() {
						view.noticeOpen = !view.noticeOpen
						c.Invalidate()
					}
				}
				if ui.IconButton(c, lucide.X, "关闭 CLI 提示").Size(22, 13).Clicked() {
					view.notice = ""
					c.Invalidate()
				}
			}, layout.H(30), layout.Middle(), layout.Gap(7), layout.PadVH(0, 8))
			if view.noticeOpen {
				ui.Scroll(c, func() {
					ui.Text(c, view.noticeDetail).Size(12).Secondary().Layout(layout.PadVH(4, 8))
				}, layout.H(66))
			}
		}).
			Bg(c.Theme.ItemHoverBg).Border(1, c.Theme.BorderSecondary).Radius(7)
	}
	w.chatComposer(c, conversation, view, provider)
}

func (w *Window) chatComposer(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	ui.Column(c, func() {
		if view.context != "" {
			ui.Row(c, func() {
				chatContextPreview(c, view.context, view.contextOpen, func() { view.contextOpen = !view.contextOpen })
				if ui.IconButton(c, lucide.X, "移除上下文").Size(24, 13).Clicked() {
					view.context, view.contextOpen = "", false
					w.scheduleChatDraft(conversation, view)
					c.Invalidate()
				}
			}, layout.Gap(4), layout.Middle())
		}
		for i, path := range view.images {
			ui.Key(c, path, func() {
				if ui.Button(c, filepath.Base(path)).Icon(lucide.X).A11yLabel("移除图片 " + filepath.Base(path)).Small().Text().Clicked() {
					view.images = append(view.images[:i], view.images[i+1:]...)
					c.Invalidate()
				}
			})
		}
		field := ui.TextArea(c, &view.draft).A11yLabel("聊天消息").Placeholder("问 "+provider.Name+"，或用 @ 引用文件和终端输出").
			Variant("borderless").AutoSize(2, 8).Layout(layout.MinW(0))
		if view.focusComposer {
			c.SetFocus(field.ID())
			view.focusComposer = false
		}
		if field.Changed() {
			w.scheduleChatDraft(conversation, view)
		}
		view.composerFocused = field.Focused()
		w.chatComposerActions(c, conversation, view, provider)
	}, layout.PadVH(6, 9), layout.Gap(4), layout.Margin(geom.Insets{Bottom: 14})).
		Border(1, c.Theme.BorderSecondary).Radius(12)
}

func chatContextPreview(c *ui.Context, quoted string, open bool, toggle func()) {
	source, _, _ := strings.Cut(quoted, "\n")
	source = strings.TrimPrefix(source, "来源：")
	ui.Column(c, func() {
		if ui.Button(c, model.SafeSummary(source)).Icon(lucide.Paperclip).Small().Text().Clicked() {
			toggle()
			c.Invalidate()
		}
		if open {
			ui.Scroll(c, func() { ui.RichText(c, ui.Span{Text: quoted, Mono: true}).Size(12).Pre() }, layout.H(105))
		}
	}, layout.MinW(0), layout.Gap(4))
}

func (w *Window) chatComposerActions(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	ui.Row(c, func() {
		models := []ui.MenuItem{{Key: "default", Label: "CLI 默认模型"}, {Key: "custom", Label: "输入模型 ID…"}}
		if provider.ID == "claude" {
			models = append(models, ui.MenuItem{Key: "sonnet", Label: "Sonnet"}, ui.MenuItem{Key: "opus", Label: "Opus"}, ui.MenuItem{Key: "haiku", Label: "Haiku"})
		}
		switch choice := chatDropdown(c, chatModelLabel(view.model), models); choice {
		case "default":
			view.model = ""
		case "custom":
			view.customModel = true
		case "":
		default:
			view.model = choice
		}
		effort := map[string]string{"": "默认", "low": "低", "medium": "中", "high": "高", "xhigh": "很高"}[view.effort]
		switch choice := chatDropdown(c, "思考 "+effort, []ui.MenuItem{
			{Key: "default", Label: "默认强度"}, {Key: "low", Label: "低"}, {Key: "medium", Label: "中"}, {Key: "high", Label: "高"}, {Key: "xhigh", Label: "很高"},
		}); choice {
		case "default":
			view.effort = ""
		case "":
		default:
			view.effort = choice
		}
		attachments := []ui.MenuItem{{Key: "file", Label: "@ 引用文件", Icon: lucide.FileText}, {Key: "terminal", Label: "引用终端输出", Icon: lucide.Terminal}}
		if provider.ID == "codex" {
			attachments = append(attachments, ui.MenuItem{Key: "image", Label: "添加图片", Icon: lucide.Image})
		}
		switch chatDropdown(c, "@ 附件", attachments) {
		case "file":
			w.pickChatReference(conversation, view)
		case "terminal":
			w.attachChatTerminal(conversation, view)
		case "image":
			w.pickChatImage(view)
		}
		ui.Row(c, func() {}, layout.Grow(1), layout.MinW(0))
		if view.host != nil && view.host.Working {
			view.submit = false
			if ui.Button(c, "停止").Icon(lucide.Square).Small().Disabled(view.sending).Clicked() {
				w.operateChat(view, conversation, "chatInterrupt", ipc.ChatRequest{}, nil)
			}
			return
		}
		blocked := view.sending || view.host == nil || conversation.PendingHandoff.ID != "" ||
			strings.TrimSpace(view.draft) == "" && view.context == "" && len(view.images) == 0
		clicked := ui.Button(c, "↑").A11yLabel("发送").Small().Primary().Disabled(blocked).Clicked()
		if (clicked || view.submit) && !blocked {
			draft, quoted := view.draft, view.context
			w.operateChat(view, conversation, "chatSend", ipc.ChatRequest{ClientID: rand.Text(), Text: draft, Context: quoted,
				Model: view.model, Effort: view.effort, Images: view.images}, func(ipc.Result) {
				if view.draft == draft {
					view.draft = ""
				}
				if view.context == quoted {
					view.context, view.contextOpen = "", false
				}
				view.images = nil
				w.scheduleChatDraft(conversation, view)
			})
		}
		view.submit = false
	}, layout.Middle(), layout.Gap(6), layout.PadVH(0, 4))
	if view.customModel {
		modal := ui.Modal(c, &view.customModel, "聊天模型").Width(360).NoFooter()
		modal.Body(func() {
			ui.Input(c, &view.model).A11yLabel("聊天模型").Placeholder("CLI 默认模型")
			if ui.Button(c, "完成").Small().Clicked() {
				view.model = strings.TrimSpace(view.model)
				view.customModel = false
			}
		})
	}
}

func chatDropdown(c *ui.Context, label string, options []ui.MenuItem) string {
	return ui.Dropdown(c, options).Trigger(ui.TriggerClick).Body(func() {
		ui.Row(c, func() {
			ui.Text(c, label).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MaxW(112))
			ui.Icon(c, lucide.ChevronDown).Size(11).Color(c.Theme.TextSecondary)
		}, layout.H(24), layout.Middle(), layout.Gap(4), layout.PadVH(0, 6)).
			Border(1, c.Theme.BorderSecondary).Radius(6)
	}).Clicked()
}
