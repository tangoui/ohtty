package window

import (
	"crypto/rand"
	"strings"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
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

func (w *Window) confirmTerminalHandoff(paneID string) {
	w.openTerminalChat(w.view.session, paneID, false)
}

func (w *Window) openTerminalChat(sessionID, paneID string, trust bool) {
	w.openTerminalChatWithID(sessionID, paneID, "", trust)
}

func (w *Window) openTerminalChatWithID(sessionID, paneID, nativeID string, trust bool) {
	w.requestTerminalChat(sessionID, paneID, nativeID, "", trust, false)
}

func (w *Window) requestTerminalChat(sessionID, paneID, nativeID, conversationID string, trust, takeover bool) {
	session := w.state.Session(sessionID)
	if !w.canHandoffChat() || session == nil || !terminalChatEligible(session.TabForPane(paneID), session.Pane(paneID)) {
		return
	}
	pane := session.Pane(paneID)
	if pane.AgentDirectory != "" {
		trust = trust || w.chatDirectoryTrusted(pane.AgentDirectory)
	} else if pane.CurrentDir != "" && !pane.CurrentDirRemote {
		trust = trust || w.chatDirectoryTrusted(pane.CurrentDir)
	} else {
		trust = trust || w.chatDirectoryTrusted(session.Dir)
	}
	w.call(ipc.Control{Op: "terminalToChat", SessionID: session.ID, PaneID: paneID,
		Chat: ipc.ChatRequest{ClientID: rand.Text(), Trusted: trust, DeferTrust: true, NativeID: nativeID, Takeover: takeover, ConversationID: conversationID}}, func(result ipc.Result) {
		w.openDraftChat(result, "")
		if target := w.state.Session(result.SessionID).Tab(result.TabID); target != nil {
			view := w.chatView(target.ConversationID)
			view.handoffCandidates = result.ChatCandidates
		}
	})
}

func (w *Window) chatTerminalBanner(c *ui.Context, conversation model.Conversation) {
	var sessionID, tabID, title string
	for _, session := range w.state.Sessions {
		if tab := session.TabForPane(conversation.Owner.Instance); tab != nil {
			sessionID, tabID, title = session.ID, tab.ID, w.tabTitle(session, *tab)
			break
		}
	}
	if conversation.Key.NativeID == "" {
		w.chatHandoffCandidates(c, conversation, sessionID, tabID)
		return
	}
	message := "对话已移交终端 · 只读历史"
	if title != "" {
		message = "对话已在「" + title + "」中继续 · 只读历史"
	}
	problem := conversation.PendingHandoff.Problem
	reopen := conversation.Key.AgentID == "codex" &&
		(conversation.CodexShared && problem != "" || strings.Contains(problem, "Codex 共享后台"))
	if reopen {
		problem = "这个 Codex 是在终端里直接启动的，聊天暂时无法接管。重新打开后会继续同一个对话。"
	}
	conversationHandoffBanner(c, lucide.Terminal, message, problem, func() {
		if tabID != "" {
			if reopen {
				if ui.Button(c, "用 ohtty 重新打开").Small().Primary().Disabled(w.busy).Clicked() {
					w.call(ipc.Control{Op: "reopenChatTerminal", SessionID: sessionID,
						Chat: ipc.ChatRequest{ConversationID: conversation.ID, Generation: conversation.Owner.Generation}}, func(result ipc.Result) {
						w.showSession(result.SessionID)
						w.selectTab(result.TabID)
						w.setPane(result.PaneID)
					})
				}
			} else {
				label := "在聊天中接管"
				if agent.ChatNeedsTrust(conversation.Key.AgentID) && !w.chatDirectoryTrusted(conversation.CWD) {
					label = "信任目录并接管"
				}
				if w.busy {
					label = "正在接管…"
				}
				if ui.Button(c, label).Small().Primary().Disabled(w.busy).Clicked() {
					w.requestTerminalChat(sessionID, conversation.Owner.Instance, "", conversation.ID, true, true)
				}
			}
			if ui.Button(c, "前往终端").Small().Icon(lucide.ArrowRight).Clicked() {
				w.showSession(sessionID)
				w.selectTab(tabID)
				w.setPane(conversation.Owner.Instance)
			}
		}
	})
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
	conversationHandoffBanner(c, lucide.ArrowUpRight, "这段对话已转到聊天「"+destination.title+"」继续", "", func() {
		if ui.Button(c, "前往聊天").Small().Primary().Clicked() {
			w.showSession(destination.session)
			w.selectTab(destination.tab)
		}
		view := w.chats[destination.conversation.ID]
		busy := w.busy || destination.conversation.PendingHandoff.ID != "" ||
			view != nil && (view.sending || view.host != nil && (view.host.Working || len(view.host.Pending) > 0))
		if ui.Button(c, "在终端里接回").Small().Disabled(busy).Clicked() {
			w.call(ipc.Control{Op: "chatToTerminal", SessionID: destination.session, TabID: destination.tab,
				Chat: ipc.ChatRequest{ClientID: rand.Text(), ConversationID: destination.conversation.ID, Generation: destination.conversation.Owner.Generation}}, func(result ipc.Result) {
				w.showSession(result.SessionID)
				w.selectTab(result.TabID)
				w.setPane(result.PaneID)
			})
		}
	})
}

func (w *Window) chatHandoffCandidates(c *ui.Context, conversation model.Conversation, sessionID, tabID string) {
	view := w.chatView(conversation.ID)
	ui.Column(c, func() {
		ui.Row(c, func() {
			ui.Text(c, "没找到这个终端的对话").Size(12.5).Secondary().Layout(layout.Grow(1), layout.MinW(0))
			if tabID != "" && ui.Button(c, "从最近对话中选择").Small().Disabled(w.busy).Clicked() {
				view.handoffCandidatesOpen = !view.handoffCandidatesOpen
				if view.handoffCandidatesOpen && len(view.handoffCandidates) == 0 {
					w.openTerminalChat(sessionID, conversation.Owner.Instance, false)
				}
			}
		}, layout.H(44), layout.Middle(), layout.Gap(8))
		if view.handoffCandidatesOpen {
			if len(view.handoffCandidates) == 0 {
				ui.Text(c, "此目录尚无可续接的已保存对话。").Size(12).Secondary()
			}
			for _, item := range view.handoffCandidates {
				ui.Key(c, item.ID, func() {
					label := item.Title + " · " + item.Updated.Local().Format("01-02 15:04")
					if ui.Button(c, label).Small().Text().Disabled(w.busy).Clicked() {
						w.openTerminalChatWithID(sessionID, conversation.Owner.Instance, item.ID, false)
					}
				})
			}
		}
	}, layout.Gap(4), layout.PadVH(0, 14)).Bg(c.Theme.ItemHoverBg)
	pickerDivider(c)
}

func (w *Window) continueChatInTerminal(view *chatView, conversation model.Conversation, tabID string) {
	sessionID := w.view.session
	w.operateChat(view, conversation, "chatToTerminal", ipc.ChatRequest{ClientID: rand.Text(), TabID: tabID}, func(result ipc.Result) {
		w.showSession(sessionID)
		w.selectTab(result.TabID)
		w.setPane(result.PaneID)
	})
}
