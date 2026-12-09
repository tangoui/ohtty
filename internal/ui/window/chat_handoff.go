package window

import (
	"crypto/rand"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

func (w *Window) canHandoffChat() bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.ChatV1 != 0
}

func terminalChatEligible(tab *model.Tab, pane *model.Pane) bool {
	if tab == nil || tab.Kind != model.TerminalTab || pane == nil ||
		pane.Status != model.Running && pane.Status != model.Exited {
		return false
	}
	return isChatAgentPane(pane) || pane.Command.Kind == model.Shell && !pane.AgentStartedAt.IsZero() &&
		agent.SessionSupportFor(agent.ID(pane.Agent)).Chat
}

func isChatAgentPane(pane *model.Pane) bool {
	if pane.Status == model.Running && pane.Command.Kind == model.Shell {
		return agent.SessionSupportFor(agent.DetectProgram(pane.Foreground)).Chat
	}
	kind := pane.Agent
	if kind == "" {
		kind = pane.Command.AgentKind()
	}
	return agent.SessionSupportFor(agent.ID(kind)).Chat
}

func (w *Window) tabChatPane(tab model.Tab) string {
	if !w.canHandoffChat() {
		return ""
	}
	for _, candidate := range []string{w.view.pane, w.lastPanes[w.view.session]} {
		for _, pane := range tab.Panes {
			if pane.ID == candidate && terminalChatEligible(&tab, &pane) {
				return pane.ID
			}
		}
	}
	for _, pane := range tab.Panes {
		if terminalChatEligible(&tab, &pane) {
			return pane.ID
		}
	}
	return ""
}

func terminalChatRestriction(pane model.Pane) string {
	provider := paneConversationProvider(pane)
	if pane.Status == model.Running && pane.Command.Kind == model.Shell {
		if running := agent.DetectProgram(pane.Foreground); running != "" {
			provider = agent.SessionProvider(running)
		}
	}
	if provider == "" {
		return ""
	}
	support := agent.SessionSupportFor(provider)
	if !support.Chat || support.Resume != agent.Supported {
		return i18n.Text("chat.resumeUnsupported")
	}
	return ""
}

func (w *Window) terminalChatTrusted(session model.Session, pane model.Pane) bool {
	if conversation := w.state.Conversations[pane.ConversationID]; conversation.ID != "" &&
		conversation.Owner.Surface == "terminal" && conversation.Owner.Instance == pane.ID {
		return w.chatDirectoryTrusted(conversation.CWD)
	}
	if pane.AgentDirectory != "" {
		return w.chatDirectoryTrusted(pane.AgentDirectory)
	}
	if pane.CurrentDir != "" && !pane.CurrentDirRemote {
		return w.chatDirectoryTrusted(pane.CurrentDir)
	}
	return w.chatDirectoryTrusted(session.Dir)
}

func (w *Window) terminalChatMenuItem(session model.Session, pane model.Pane, key, label, shortcut string) ui.MenuItem {
	item := ui.MenuItem{Key: key, Label: label, Icon: lucide.MessageCircle, Shortcut: shortcut}
	if reason := terminalChatRestriction(pane); reason != "" {
		item.Disabled = true
		item.Label = i18n.Text("chat.actionRestriction", "action", label, "reason", reason)
	} else if agent.ChatNeedsTrust(paneConversationProvider(pane)) && !w.terminalChatTrusted(session, pane) {
		item.Label = i18n.Text("chat.trustDirectoryAction", "action", label)
	}
	return item
}

func (w *Window) confirmTerminalHandoff(paneID string) {
	w.requestTerminalChat(w.view.session, paneID, "", false)
}

func (w *Window) requestTerminalChat(sessionID, paneID, nativeID string, trust bool) {
	session := w.state.Session(sessionID)
	if !w.canHandoffChat() || session == nil {
		return
	}
	pane := session.Pane(paneID)
	if pane == nil || !pane.ChatOpen && !terminalChatEligible(session.TabForPane(paneID), pane) && w.state.Conversations[pane.ConversationID].Owner.Surface != "chat" {
		return
	}
	trust = trust || w.terminalChatTrusted(*session, *pane)
	request := ipc.ChatRequest{ClientID: rand.Text(), Trusted: trust, DeferTrust: true, NativeID: nativeID, Takeover: true}
	if current := w.state.Conversations[pane.ConversationID]; current.Owner.Surface == "terminal" && current.Owner.Instance == paneID || current.Owner.Surface == "chat" {
		request.ConversationID, request.Generation = current.ID, current.Owner.Generation
	}
	w.call(ipc.Control{Op: "terminalToChat", SessionID: sessionID, PaneID: paneID, Chat: request}, func(result ipc.Result) {
		if target := w.state.Session(result.SessionID).Tab(result.TabID); target != nil {
			conversationID := target.ConversationID
			if pane := w.state.Session(result.SessionID).Pane(result.PaneID); pane != nil {
				conversationID = pane.ConversationID
			}
			view := w.chatView(conversationID)
			view.handoffCandidates = result.ChatCandidates
			view.handoffProblem = result.ChatHandoffProblem
			view.handoffAuthRequired = result.ChatAuthRequired
			view.next = time.Time{}
			if current := w.state.Conversations[conversationID]; current.Owner.Surface == "chat" {
				if result.ChatHost != nil {
					view.host = result.ChatHost
				}
				view.focusComposer = true
			}
		}
		w.openDraftChat(result, "")
		if result.PaneID != "" {
			w.setPane(result.PaneID)
		}
	})
}

func (w *Window) terminalHandoffSource(conversation model.Conversation) (*model.Session, *model.Pane) {
	if conversation.Owner.Surface == "terminal" {
		for i := range w.state.Sessions {
			session := &w.state.Sessions[i]
			if pane := session.Pane(conversation.Owner.Instance); pane != nil {
				return session, pane
			}
		}
	}
	return nil, nil
}

func (w *Window) chatTerminalProblem(conversation model.Conversation, view *chatView) string {
	if w.busy {
		return i18n.Text("chat.switchingToChat")
	}
	problem := terminalHandoffProblem(conversation, view)
	if codexReopenRequired(problem) {
		return i18n.Text("chat.codexReopenProblem")
	}
	if problem == "" {
		problem = i18n.Text("chat.trySwitchingAgain")
	}
	return problem
}

func terminalHandoffProblem(conversation model.Conversation, view *chatView) string {
	if view.handoffProblem != "" {
		return view.handoffProblem
	}
	return conversation.PendingHandoff.Problem
}

func codexReopenRequired(problem string) bool {
	// Older daemons and saved handoffs identify this condition by its original
	// Chinese message. Keep recognizing that payload after a language change.
	const legacy = "这个 Codex 是在终端里直接启动的，聊天暂时无法接管。重新打开后会继续同一个对话。"
	return problem == "chat.codexReopenProblem" || problem == legacy
}

func chatStatus(c *ui.Context, embedded bool, title, detail string, actions func()) {
	ui.Column(c, func() {
		chatColumn(c, func() {
			ui.Column(c, func() {
				ui.Text(c, title).Size(17).Weight(text.Semibold).Layout(layout.MinW(0))
				ui.Text(c, detail).Size(13).Secondary().Layout(layout.MinW(0))
				actions()
			}, layout.MaxW(420), layout.MinW(0), layout.Gap(9))
		}, embedded)
	}, layout.Grow(1), layout.MinH(0), layout.Center())
}

func (w *Window) chatAuthenticationStatus(c *ui.Context, tabID, paneID string, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	source, pane := w.terminalHandoffSource(conversation)
	canReturn := pane != nil && pane.Status == model.Running
	detail := i18n.Text("chat.signInToContinue")
	if canReturn {
		detail = i18n.Text("chat.returnAndSignIn")
	}
	chatStatus(c, paneID != "", i18n.Text("chat.agentNeedsSignIn", "agent", provider.Name), detail, func() {
		ui.Row(c, func() {
			if ui.Button(c, i18n.Text("chat.backToTerminal")).Small().Primary().Disabled(w.busy).Clicked() {
				if canReturn && paneID != "" {
					w.continueChatInTerminal(view, conversation, tabID, paneID)
				} else if canReturn {
					w.switchChatToTerminal(*w.state.Session(w.view.session).Tab(tabID), conversation, view)
				} else {
					w.call(ipc.Control{Op: "createTab", SessionID: w.view.session, Dir: conversation.CWD,
						Command: model.Command{Kind: model.AgentTool, AgentName: provider.ID}}, func(result ipc.Result) {
						w.activateTabLocally(result.TabID)
						w.setPane(result.PaneID)
					})
				}
			}
			if !canReturn && ui.Button(c, i18n.Text("chat.retryAfterSignIn")).Small().Disabled(w.busy || view.sending || conversation.PendingHandoff.Stage == "starting").Clicked() {
				if conversation.Owner.Surface == "chat" {
					w.operateChat(view, conversation, "chatWake", ipc.ChatRequest{Trusted: conversation.Trusted}, nil)
				} else if source != nil {
					w.requestTerminalChat(source.ID, pane.ID, "", false)
				}
			}
		}, layout.WrapItems(), layout.Gap(8))
		if view.problem != "" {
			ui.Text(c, chatProblemText(view.problem)).Size(12).Secondary().Layout(layout.MinW(0))
		}
	})
}

func (w *Window) chatTerminalRetry(c *ui.Context, conversation model.Conversation, view *chatView) {
	source, _ := w.terminalHandoffSource(conversation)
	problem := terminalHandoffProblem(conversation, view)
	trust := agent.ChatNeedsTrust(conversation.Key.AgentID) && !w.chatDirectoryTrusted(conversation.CWD)
	ui.Row(c, func() {
		label := i18n.Text("chat.retry")
		if conversation.Key.AgentID == "codex" && conversation.Key.NativeID == "" {
			label = i18n.Text("chat.identifyAgain")
		}
		if trust {
			label = i18n.Text("chat.trustAndRetry")
		}
		if ui.Button(c, label).Small().Text().Disabled(w.busy || source == nil).Clicked() {
			w.requestTerminalChat(source.ID, conversation.Owner.Instance, "", trust)
		}
		if source != nil && conversation.Key.AgentID == "codex" && codexReopenRequired(problem) {
			if ui.Button(c, i18n.Text("chat.reopenWithOhtty")).Small().Text().Disabled(w.busy).Clicked() {
				w.call(ipc.Control{Op: "reopenChatTerminal", SessionID: source.ID,
					Chat: ipc.ChatRequest{ConversationID: conversation.ID, Generation: conversation.Owner.Generation, PaneID: chatOpenPaneID(source.Pane(conversation.Owner.Instance))}}, func(result ipc.Result) {
					w.showSession(result.SessionID)
					w.selectTab(result.TabID)
					w.setPane(result.PaneID)
				})
			}
		}
		if conversation.Key.NativeID == "" && len(view.handoffCandidates) > 0 {
			if ui.Button(c, i18n.Text("chat.pickRecentConversation")).Small().Text().Disabled(w.busy || source == nil).Clicked() {
				view.handoffCandidatesOpen = !view.handoffCandidatesOpen
			}
		}
	}, layout.WrapItems(), layout.End(), layout.Middle(), layout.Gap(6))
	if source != nil && conversation.Key.NativeID == "" && view.handoffCandidatesOpen {
		for _, item := range view.handoffCandidates {
			ui.Key(c, item.ID, func() {
				label := item.Title + " · " + item.Updated.Local().Format("01-02 15:04")
				if ui.Button(c, label).Small().Text().Disabled(w.busy).Clicked() {
					w.requestTerminalChat(source.ID, conversation.Owner.Instance, item.ID, trust)
				}
			})
		}
	}
	ui.Column(c, func() {
		ui.TextArea(c, &view.draft).A11yLabel(i18n.Text("chat.message")).Disabled(true).Variant("borderless").AutoSize(2, 2).Layout(layout.MinW(0))
	}, layout.PadVH(6, 9)).Border(1, c.Theme.BorderSecondary).Radius(12)
	view.composerFocused = false
}

func conversationHandoffBanner(c *ui.Context, glyph *icon.Icon, message, detail string, actions func()) {
	chatColumn(c, func() {
		ui.Row(c, func() {
			ui.Icon(c, glyph).Size(15).Color(theme.Hex("#22a05b"))
			ui.Column(c, func() {
				ui.Text(c, message).Size(12.5)
				if detail != "" {
					ui.Text(c, detail).Size(12).Secondary()
				}
			}, layout.Grow(1), layout.MinW(0), layout.Gap(4))
			actions()
		}, layout.Middle(), layout.Gap(8), layout.PadVH(9, 12)).
			Bg(c.Theme.ItemHoverBg).Border(1, c.Theme.BorderSecondary).Radius(9)
	})
}

type paneChatDestination struct {
	conversation model.Conversation
	session      string
	tab          string
	title        string
}

func (w *Window) paneChatDestination(pane model.Pane) (paneChatDestination, bool) {
	conversation, ok := w.state.Conversations[pane.ConversationID]
	if !ok || conversation.Owner.Surface != "chat" {
		return paneChatDestination{}, false
	}
	for _, session := range w.state.Sessions {
		for _, tab := range session.Tabs {
			if tab.Kind == model.ChatTab && tab.ConversationID == conversation.ID {
				return paneChatDestination{conversation, session.ID, tab.ID, w.tabTitle(session, tab)}, true
			}
		}
	}
	return paneChatDestination{}, false
}

func (w *Window) terminalChatBanner(c *ui.Context, destination paneChatDestination) {
	conversationHandoffBanner(c, lucide.ArrowUpRight, i18n.Text("chat.continuedInChat", "title", destination.title), "", func() {
		if ui.Button(c, i18n.Text("chat.goToChat")).Small().Primary().Clicked() {
			w.showSession(destination.session)
			w.selectTab(destination.tab)
		}
		view := w.chats[destination.conversation.ID]
		busy := w.busy || destination.conversation.PendingHandoff.ID != "" ||
			view != nil && (view.sending || view.host != nil && (view.host.Working || len(view.host.Pending) > 0))
		if ui.Button(c, i18n.Text("chat.continueInTerminal")).Small().Disabled(busy).Clicked() {
			w.call(ipc.Control{Op: "chatToTerminal", SessionID: destination.session, TabID: destination.tab,
				Chat: ipc.ChatRequest{ClientID: rand.Text(), ConversationID: destination.conversation.ID, Generation: destination.conversation.Owner.Generation}}, func(result ipc.Result) {
				w.showSession(result.SessionID)
				w.selectTab(result.TabID)
				w.setPane(result.PaneID)
			})
		}
	})
}

func (w *Window) chatTerminalReturnRetry(c *ui.Context, tabID, paneID string, conversation model.Conversation, view *chatView) {
	pending := conversation.PendingHandoff
	problem := view.problem
	if problem == "" {
		problem = pending.Problem
	}
	ui.Row(c, func() {
		problem := chatProblemText(problem)
		ui.Tooltip(c, problem, func() {
			ui.Text(c, problem).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		})
		if ui.Button(c, i18n.Text("chat.retry")).Small().Text().Disabled(view.sending || pending.Stage == "releasing").Clicked() {
			w.continueChatInTerminal(view, conversation, tabID, paneID)
		}
	}, layout.Middle(), layout.Gap(6))
}

func (w *Window) continueChatInTerminal(view *chatView, conversation model.Conversation, tabID, paneID string) {
	sessionID := w.view.session
	w.operateChat(view, conversation, "chatToTerminal", ipc.ChatRequest{ClientID: rand.Text(), TabID: tabID, PaneID: paneID}, func(result ipc.Result) {
		w.showSession(sessionID)
		w.selectTab(result.TabID)
		w.setPane(result.PaneID)
	})
}
