package window

import (
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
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
		ui.Text(c, i18n.Text("chat.closed")).Secondary()
		return
	}
	view := w.chatView(conversation.ID)
	provider, _ := agent.Lookup(conversation.Key.AgentID)
	ui.Key(c, "chat-"+conversation.ID, func() {
		ui.Column(c, func() {
			w.chatHeader(c, tab, conversation, view, provider)
			w.chatBody(c, tab.ID, "", conversation, view, provider, false)
		}, layout.Fill(), layout.MinW(0), layout.MinH(0))
	})
}

func chatOpenPaneID(pane *model.Pane) string {
	if pane != nil && pane.ChatOpen {
		return pane.ID
	}
	return ""
}

func (w *Window) paneChat(c *ui.Context, tabID string, pane model.Pane, narrow bool) {
	conversation := w.state.Conversations[pane.ConversationID]
	provider, _ := agent.Lookup(conversation.Key.AgentID)
	ui.Key(c, "chat-"+conversation.ID, func() {
		ui.Column(c, func() {
			w.chatBody(c, tabID, pane.ID, conversation, w.chatView(conversation.ID), provider, narrow)
		}, layout.Fill(), layout.MinW(0), layout.MinH(0)).Clip()
	})
}

func (w *Window) chatBody(c *ui.Context, tabID, paneID string, conversation model.Conversation, view *chatView, provider agent.Descriptor, narrow bool) {
	embedded := paneID != ""
	if conversation.Owner.Surface == "terminal" && (view.handoffAuthRequired ||
		conversation.ChatAuthRequired && view.handoffProblem == "") ||
		conversation.Owner.Surface == "chat" && conversation.ChatAuthRequired {
		w.chatAuthenticationStatus(c, tabID, paneID, conversation, view, provider)
		return
	}
	if conversation.Owner.Surface == "terminal" {
		chatStatus(c, embedded, i18n.Text("chat.awaitingTerminal"), w.chatTerminalProblem(conversation, view), func() {})
		chatColumn(c, func() { w.chatTerminalRetry(c, conversation, view) }, embedded)
		return
	}
	w.fetchChat(conversation, view)
	w.chatTimeline(c, conversation, view, provider, embedded)
	ui.Column(c, func() {
		chatColumn(c, func() {
			if view.retryTerminal || conversation.PendingHandoff.Target == "terminal" && conversation.PendingHandoff.Problem != "" {
				w.chatTerminalReturnRetry(c, tabID, paneID, conversation, view)
			}
			w.chatFooter(c, conversation, view, provider, paneID, narrow)
		}, embedded)
	}, layout.Shrink(0), layout.MinW(0))
}

func chatColumn(c *ui.Context, body func(), embedded ...bool) {
	margin := max(32, min(48, c.Size().W*.035))
	if len(embedded) != 0 && embedded[0] {
		margin = 8
	}
	ui.Row(c, func() {
		ui.Column(c, body, layout.Grow(1), layout.MaxW(1160), layout.MinW(0), layout.Gap(8))
	}, layout.Center(), layout.MinW(0), layout.PadVH(0, margin))
}

func (w *Window) chatHeader(c *ui.Context, tab model.Tab, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	modelName := composerModelLabel(w.composerState(view), conversation.Composer.Model)
	w.agentContentHeader(c, provider.ID, conversation.CWD, modelName, func() {
		if conversation.Owner.Surface == "chat" && view.title == "" && conversation.Title == "" && len(view.rows) == 0 {
			switch choice := chatDropdown(c, provider.Name, []ui.MenuItem{
				{Key: "claude", Label: "Claude Code", Icon: agentMenuIcon(c, "claude"), Disabled: provider.ID == "claude"},
				{Key: "codex", Label: "Codex", Icon: agentMenuIcon(c, "codex"), Disabled: provider.ID == "codex"},
			}); choice {
			case "claude", "codex":
				w.openChatContext(agent.ID(choice), "", conversation.CWD, view.draft, view.context)
			}
		} else {
			ui.Text(c, provider.Name).Weight(text.Semibold).NoWrap()
		}
	}, "chat", w.chatTerminalSwitchBlocked(conversation, view), "", func() {
		w.switchChatToTerminal(tab, conversation, view)
	}, func() {
		options := []ui.MenuItem{
			{Key: "fork", Label: i18n.Text("chat.fork"), Icon: lucide.GitFork, Disabled: conversation.Key.NativeID == "" ||
				conversation.PendingHandoff.ID != "" || agent.SessionSupportFor(provider.ID).Fork != agent.Supported},
			{Key: "context", Label: i18n.Text("chat.newWithContext"), Icon: lucide.MessageCircle, Disabled: len(view.rows) == 0},
			{Key: "id", Label: i18n.Text("chat.copyConversationID"), Icon: lucide.Copy, Disabled: conversation.Key.NativeID == ""},
			{Divider: true},
			{Key: "close", Label: i18n.Text("chat.closeTab"), Icon: lucide.X},
		}
		switch dismissibleDropdown(c, ui.Dropdown(c, options).Trigger(ui.TriggerClick), func() {
			ui.IconButton(c, lucide.Ellipsis, i18n.Text("chat.actions")).Size(22, 16).NoHoverBg()
		}).Clicked() {
		case "fork":
			w.forkTerminalConversation(ipc.Control{SessionID: w.view.session, TabID: tab.ID,
				Chat: ipc.ChatRequest{ConversationID: conversation.ID, Generation: conversation.Owner.Generation}})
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
	})
}

func (w *Window) chatTimeline(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor, embedded ...bool) {
	rows := view.rows
	if len(rows) == 0 && (view.host == nil || len(view.host.Pending) == 0) {
		ui.Column(c, func() {
			ui.Scroll(c, func() {
				chatColumn(c, func() { w.chatWelcome(c, conversation, view, provider) }, embedded...)
			}, layout.Stretch(), layout.MaxH(max(120, c.Size().H-228)), layout.MinH(0))
		}, layout.Grow(1), layout.MinH(0), layout.Center()).Clip()
		return
	}
	scroll := ui.Scroll(c, func() {
		chatColumn(c, func() {
			ui.Column(c, func() {
				for _, event := range rows {
					ui.Key(c, "chat-event-"+event.ID, func() { w.chatMessage(c, view, event, conversation.CWD) })
				}
				if view.host != nil {
					for _, event := range view.host.Pending {
						ui.Key(c, "chat-request-"+event.Request, func() { w.renderChatRequest(c, view, conversation, event) })
					}
				}
			}, layout.PadVH(16, 0), layout.Gap(16), layout.MinW(0)).
				Semantics(a11y.RoleGroup, i18n.Text("chat.messages"))
		}, embedded...)
	}, layout.Grow(1), layout.MinH(0))
	_, offset := scroll.Offset()
	_, bottom := scroll.MaxOffset()
	if bottom-offset > 12 {
		chatColumn(c, func() {
			ui.Row(c, func() {
				if ui.Button(c, i18n.Text("chat.jumpToLatest")).Small().Text().Clicked() {
					scroll.ScrollTo(0, bottom)
				}
			}, layout.End())
		}, embedded...)
	}
}

func (w *Window) chatMessage(c *ui.Context, view *chatView, event agent.ChatEvent, dir string) {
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
				Semantics(a11y.RoleButton, i18n.Text("chat.toolCall", "tool", model.SafeSummary(title)))
			if row.Focusable(input.CursorPointer).Clicked {
				view.expandedTools[event.ID] = !view.expandedTools[event.ID]
				c.Invalidate()
			}
			if view.expandedTools[event.ID] {
				pickerDivider(c)
				ui.Column(c, func() {
					ui.RichText(c, ui.Span{Text: event.Text, Mono: true}).Size(12).Pre()
					if event.ExitCode != nil {
						ui.Text(c, i18n.Text("chat.exitCode", "code", *event.ExitCode)).Size(12).Secondary()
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
					// Attached images and files appear as paths; they open on click.
					if spans := chatTextSpans(message, dir, w.home); len(spans) == 1 && spans[0].Link == "" {
						ui.Text(c, message)
					} else if link := ui.RichText(c, spans...).ClickedLink(); link != "" {
						w.openLink(link, true)
					}
				}
				if event.Context != "" {
					chatContextPreview(c, event.Context, view.expandedTools[event.ID], 20, func() {
						view.expandedTools[event.ID] = !view.expandedTools[event.ID]
					})
				}
			}, layout.MaxW(500), layout.MinW(0), layout.Gap(6), layout.PadVH(8, 12)).
				Bg(c.Theme.ItemHoverBg).Radius(12)
		}, layout.End())
	case event.Role == "assistant":
		if content := strings.TrimSpace(event.Text); content != "" {
			if link := ui.Markdown(c, view.linkified(event.ID, content, dir, w.home)).ReadOnlyTasks(true).ClickedLink(); link != "" {
				w.openLink(link, true)
			}
		}
	case event.Text != "":
		ui.Text(c, event.Text).Size(12).Secondary()
	}
}

func (w *Window) chatWelcome(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	ui.Column(c, func() {
		agentBadge(c, provider.ID, 44)
		ui.Text(c, i18n.Text("chat.startWithAgent", "agent", provider.Name)).Size(20).Weight(text.Semibold)
		location := homePath(w.home, conversation.CWD)
		ui.Tooltip(c, location, func() {
			ui.Text(c, compactDirectoryLabel(location)+" · "+composerModelLabel(w.composerState(view), conversation.Composer.Model)).Size(12).Secondary().NoWrap().Ellipsis()
		})
	}, layout.Middle(), layout.Gap(8), layout.PadVH(0, 10))
	if conversation.Owner.Surface != "chat" {
		return
	}
	if agent.ChatNeedsTrust(provider.ID) && !conversation.Trusted && conversation.Key.NativeID == "" {
		ui.Row(c, func() {
			ui.Text(c, i18n.Text("chat.trustRequired", "agent", provider.Name)).Size(12).Secondary().Layout(layout.Grow(1), layout.MinW(0))
			if ui.Button(c, i18n.Text("chat.trustAndStart")).Small().Disabled(view.sending).Clicked() {
				w.operateChat(view, conversation, "chatWake", ipc.ChatRequest{Trusted: true}, nil)
			}
		}, layout.Middle(), layout.Gap(6))
	}
	suggestions := []struct {
		title, detail, draft string
		attachTerminal       bool
	}{
		{i18n.Text("chat.suggestionExplainTitle"), i18n.Text("chat.suggestionExplainDetail"), i18n.Text("chat.suggestionExplainDraft"), false},
		{i18n.Text("chat.suggestionContinueTitle"), i18n.Text("chat.suggestionContinueDetail"), i18n.Text("chat.suggestionContinueDraft"), true},
		{i18n.Text("chat.suggestionFixTitle"), i18n.Text("chat.suggestionFixDetail"), i18n.Text("chat.suggestionFixDraft"), false},
		{i18n.Text("chat.suggestionScriptTitle"), i18n.Text("chat.suggestionScriptDetail"), i18n.Text("chat.suggestionScriptDraft"), false},
	}
	cards := ui.Div(c, layout.Dir(layout.Column), layout.Gap(8), layout.MinW(0))
	columns := 2
	if width := cards.Rect().W; width >= 800 {
		columns = 4
	} else if width == 0 {
		c.Invalidate()
	}
	cards.Body(func() {
		for start := 0; start < len(suggestions); start += columns {
			ui.Row(c, func() {
				for _, suggestion := range suggestions[start : start+columns] {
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
						if suggestion.attachTerminal {
							w.attachChatTerminal(conversation, view)
						}
						view.focusComposer = true
						w.scheduleChatDraft(conversation, view)
						c.Invalidate()
					}
				}
			}, layout.Gap(8))
		}
	})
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
	view.problem = localizedChatProblem("chat.noTerminalOutput")
}

func compactDirectoryLabel(location string) string {
	runes := []rune(location)
	const limit = 38
	if len(runes) <= limit {
		return location
	}
	return string(runes[:13]) + "…" + string(runes[len(runes)-(limit-14):])
}

func (w *Window) chatFooter(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor, paneID string, narrow bool) {
	if view.problem != "" && !view.retryTerminal {
		ui.Text(c, chatProblemText(view.problem)).Size(12).Secondary()
	}
	if view.host == nil && view.historyReady && conversation.Key.NativeID != "" {
		busy := view.sending || conversation.PendingHandoff.Stage == "starting"
		if ui.Button(c, i18n.Text("chat.resume")).Small().Disabled(busy).Clicked() {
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
					label := i18n.Text("chat.noticeShow")
					if view.noticeOpen {
						label = i18n.Text("chat.noticeHide")
					}
					if ui.Button(c, label).Small().Text().Clicked() {
						view.noticeOpen = !view.noticeOpen
						c.Invalidate()
					}
				}
				if ui.IconButton(c, lucide.X, i18n.Text("chat.dismissCLINotice")).Size(22, 13).Clicked() {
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
	w.chatComposer(c, conversation, view, provider, paneID, narrow)
	w.composerModelPicker(c, conversation, view)
	w.composerPermissionPicker(c, conversation, view)
	if paneID == "" {
		w.composerStatus(c, conversation)
	}
}

func (w *Window) chatComposer(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor, paneID string, narrow bool) {
	bottom := float32(0)
	if paneID != "" {
		bottom = 6
	}
	ui.Column(c, func() {
		if view.context != "" {
			ui.Row(c, func() {
				chatContextPreview(c, view.context, view.contextOpen, 28, func() { view.contextOpen = !view.contextOpen })
				if ui.IconButton(c, lucide.X, i18n.Text("chat.removeContext")).Size(24, 13).Clicked() {
					view.context, view.contextOpen = "", false
					w.scheduleChatDraft(conversation, view)
					c.Invalidate()
				}
			}, layout.Gap(4), layout.Middle())
		}
		for i, path := range view.images {
			ui.Key(c, path, func() {
				if ui.Button(c, filepath.Base(path)).Icon(lucide.X).A11yLabel(i18n.Text("chat.removeImage", "file", filepath.Base(path))).Small().Text().Clicked() {
					view.images = append(view.images[:i], view.images[i+1:]...)
					c.Invalidate()
				}
			})
		}
		field := ui.TextArea(c, &view.draft).A11yLabel(i18n.Text("chat.message")).Placeholder(i18n.Text("chat.messagePlaceholder", "agent", provider.Name)).
			Variant("borderless").AutoSize(2, 8).Layout(layout.MinW(0))
		if view.focusComposer || paneID != "" && w.view.pane == paneID && w.focusPending {
			w.focusPending = false
			c.SetFocus(field.ID())
			view.focusComposer = false
		}
		if field.Changed() {
			w.scheduleChatDraft(conversation, view)
		}
		view.composerFocused = field.Focused()
		if view.composerFocused && paneID != "" && w.view.pane != paneID {
			w.view.pane = paneID
			w.rememberPane(paneID)
			w.invalidate()
		}
		w.chatComposerActions(c, conversation, view, provider, narrow)
	}, layout.PadVH(8, 9), layout.Gap(4), layout.Shrink(0), layout.MinW(0), layout.Margin(geom.Insets{Bottom: bottom})).
		Border(1, c.Theme.BorderSecondary).Radius(12).Semantics(a11y.RoleGroup, i18n.Text("chat.editMessage"))
}

func chatContextPreview(c *ui.Context, quoted string, open bool, height float32, toggle func()) {
	source, _, _ := strings.Cut(quoted, "\n")
	for _, lang := range []i18n.Language{i18n.Chinese, i18n.English} {
		if label, ok := strings.CutPrefix(source, i18n.T(lang, "chat.contextSourcePrefix")); ok {
			source = label
			break
		}
	}
	ui.Column(c, func() {
		if ui.Button(c, model.SafeSummary(source)).Icon(lucide.Paperclip).Small().Text().Layout(layout.H(height), layout.PadVH(0, 4)).Clicked() {
			toggle()
			c.Invalidate()
		}
		if open {
			ui.Scroll(c, func() { ui.RichText(c, ui.Span{Text: quoted, Mono: true}).Size(12).Pre() }, layout.H(105))
		}
	}, layout.MinW(0), layout.Gap(4))
}

func chatDropdown(c *ui.Context, label string, options []ui.MenuItem) string {
	return dismissibleDropdown(c, ui.Dropdown(c, options).Trigger(ui.TriggerClick), func() {
		ui.Row(c, func() {
			ui.Text(c, label).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MaxW(112))
			ui.Icon(c, lucide.ChevronDown).Size(11).Color(c.Theme.TextSecondary)
		}, layout.H(24), layout.Middle(), layout.Gap(4), layout.PadVH(0, 6)).
			Border(1, c.Theme.BorderSecondary).Radius(6)
	}).Clicked()
}
