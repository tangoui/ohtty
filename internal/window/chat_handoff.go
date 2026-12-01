package window

import (
	"crypto/rand"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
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
		(pane.Agent == model.Claude || pane.Agent == model.Codex)
}

func isChatAgentPane(pane *model.Pane) bool {
	if pane.Status == model.Running && pane.Command.Kind == model.Shell {
		return pane.Foreground == string(model.Claude) || pane.Foreground == string(model.Codex)
	}
	kind := pane.Agent
	if kind == "" {
		kind = pane.Command.AgentKind()
	}
	return kind == model.Claude || kind == model.Codex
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
	ui.Row(c, func() {
		ui.Row(c, func() {}, layout.W(7), layout.H(7), layout.Shrink(0)).Bg(theme.Hex("#22a05b")).Radius(4)
		ui.Tooltip(c, message, func() {
			ui.Text(c, message).Size(12.5).Secondary().NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		})
		if tabID != "" {
			label := "在聊天中接管"
			if conversation.Key.AgentID == "claude" && !w.chatDirectoryTrusted(conversation.CWD) {
				label = "信任目录并接管"
			}
			if w.busy {
				label = "正在接管…"
			}
			if ui.Button(c, label).Small().Primary().Disabled(w.busy).Clicked() {
				w.requestTerminalChat(sessionID, conversation.Owner.Instance, "", conversation.ID, true, true)
			}
			if ui.Button(c, "前往终端").Small().Icon(lucide.ArrowRight).Clicked() {
				w.showSession(sessionID)
				w.selectTab(tabID)
				w.setPane(conversation.Owner.Instance)
			}
		}
	}, layout.H(44), layout.Middle(), layout.Gap(8), layout.PadVH(0, 14)).Bg(c.Theme.ItemHoverBg)
	if problem := conversation.PendingHandoff.Problem; problem != "" {
		ui.Text(c, problem).Secondary().Size(12).Layout(layout.PadVH(5, 14))
	}
	pickerDivider(c)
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
