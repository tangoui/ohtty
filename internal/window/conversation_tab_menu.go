package window

import (
	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

func (entry conversationTab) surface() string {
	if entry.tab.Kind == model.ChatTab || entry.pane != nil && entry.pane.ChatOpen {
		return "chat"
	}
	return "terminal"
}

func (w *Window) conversationMenuItems(session model.Session, entry conversationTab) []ui.MenuItem {
	group := entry.group
	conversation := group.conversation
	pending := conversation.PendingHandoff.ID != "" && conversation.PendingHandoff.Problem == ""
	hasNative := agent.ValidSessionID(group.provider, conversation.Key.NativeID)
	if group.terminal.pane != nil {
		hasNative = hasNative || agent.ValidSessionID(group.provider, group.terminal.pane.AgentID)
	}
	view := w.chats[conversation.ID]
	busyChat := view != nil && (view.sending || view.host != nil && (view.host.Working || len(view.host.Pending) > 0))
	terminal := ui.MenuItem{Key: "terminal", Label: i18n.Text("sidebar.continueInTerminal"), Icon: lucide.Terminal, Disabled: pending}
	chat := ui.MenuItem{Key: "chat", Label: i18n.Text("sidebar.continueUsingChat"), Icon: lucide.MessageCircle, Disabled: pending}
	switch conversation.Owner.Surface {
	case "chat":
		terminal.Disabled = pending || !hasNative || busyChat
		if !hasNative {
			terminal.Label = i18n.Text("sidebar.continueInTerminalWithoutID")
		}
	case "terminal", "":
		source, pane := w.terminalHandoffSource(conversation)
		if conversation.Owner.Surface == "" {
			source, pane = &session, group.terminal.pane
		}
		if source == nil || pane == nil {
			terminal.Disabled, chat.Disabled = true, true
			break
		}
		chat = w.terminalChatMenuItem(*source, *pane, chat.Key, chat.Label, "")
		chat.Disabled = chat.Disabled || pending || !terminalChatEligible(source.TabForPane(pane.ID), pane)
	}
	return []ui.MenuItem{
		terminal,
		chat,
		{Key: "fork", Label: i18n.Text("sidebar.forkConversation"), Icon: lucide.GitFork, Disabled: pending || !hasNative || agent.SessionSupportFor(group.provider).Fork != agent.Supported},
		{Divider: true},
		{Key: "close", Label: i18n.Text("sidebar.closeCurrentView"), Icon: lucide.X, Disabled: pending},
	}
}

func (w *Window) sidebarConversationMenu(c *ui.Context, session model.Session, entry conversationTab, title string, selected bool) bool {
	shape := entry.shape()
	label := i18n.Text("sidebar.conversationViewMenu", "name", title, "view", shape)
	glyph := lucide.Terminal
	if entry.surface() == "chat" {
		glyph = lucide.CircleDashed
	}
	chosen := false
	ui.Row(c, func() {
		choice := dismissibleDropdown(c, ui.Dropdown(c, w.conversationMenuItems(session, entry)[:2]).Trigger(ui.TriggerClick), func() {
			if w.sidebarPixels() < 224 {
				shapeMenuTrigger(c, "", label, glyph, selected)
			} else {
				shapeMenuTrigger(c, shape, label, lucide.ChevronDown, selected)
			}
		}).Clicked()
		if choice != "" {
			w.conversationAction(session, entry, choice)
			chosen = true
		}
	}, layout.Shrink(0), layout.Middle())
	return chosen
}

func shapeMenuTrigger(c *ui.Context, title, label string, glyph *icon.Icon, selected bool) {
	color := c.Theme.TextSecondary
	if selected {
		color = c.Theme.Text
	}
	padding := layout.PadVH(0, 5)
	if title == "" {
		padding = layout.W(22)
	}
	var pictogram *ui.IconW
	var caption *ui.Label
	button := ui.Row(c, func() {
		// A labelled trigger reads like a dropdown: the view, then its chevron.
		if title != "" {
			caption = ui.Text(c, title).Size(c.Theme.FontSizeSM).Weight(text.Regular).Color(color).NoWrap()
		}
		pictogram = ui.Icon(c, glyph).Size(12).Color(color)
	}, layout.H(20), layout.Center(), layout.Shrink(0), layout.Gap(3), padding).
		Semantics(a11y.RoleButton, label).Border(1, c.Theme.BorderSecondary).Radius(c.Theme.RadiusSM)
	action := button.Focusable(input.CursorPointer)
	if selected || action.Hovered {
		button.Border(1, c.Theme.Border)
	}
	if action.Hovered {
		button.Bg(c.Theme.ItemHoverBg)
		pictogram.Color(c.Theme.Text)
		if caption != nil {
			caption.Color(c.Theme.Text)
		}
	}
	if action.FocusVisible {
		button.Border(1, c.Theme.FocusRing)
	}
}

func (w *Window) conversationAction(session model.Session, entry conversationTab, action string) {
	group, conversation := entry.group, entry.group.conversation
	terminal := group.terminal
	switch action {
	case "terminal":
		if entry.pane != nil && entry.pane.ChatOpen {
			w.selectConversationEntry(session.ID, entry)
			w.continueChatInTerminal(w.chatView(conversation.ID), conversation, entry.tab.ID, entry.pane.ID)
			return
		}
		if conversation.Owner.Surface == "chat" && group.chat.ID != "" {
			w.showSession(session.ID)
			w.continueChatInTerminal(w.chatView(conversation.ID), conversation, group.chat.ID, "")
		} else if source, pane := w.terminalHandoffSource(conversation); source != nil {
			tab := source.TabForPane(pane.ID)
			if pane.Status != model.Running && pane.Command.Kind != model.Shell {
				w.showSession(source.ID)
				w.activateTabLocally(tab.ID)
				w.restart(pane.ID)
			} else {
				w.selectConversationEntry(source.ID, conversationTab{tab: *tab, pane: pane})
			}
		} else if terminal.pane != nil {
			w.selectConversationEntry(session.ID, conversationTab{tab: terminal.tab, pane: terminal.pane})
		}
	case "chat":
		if entry.pane != nil && entry.pane.ChatOpen {
			w.selectConversationEntry(session.ID, entry)
			return
		}
		if conversation.Owner.Surface == "chat" && group.chat.ID != "" {
			w.selectConversationEntry(session.ID, conversationTab{tab: group.chat})
			return
		}
		if source, pane := w.terminalHandoffSource(conversation); source != nil {
			w.requestTerminalChat(source.ID, pane.ID, "", true)
		} else if conversation.Owner.Surface == "" && terminal.pane != nil {
			w.requestTerminalChat(session.ID, terminal.pane.ID, "", true)
		}
	case "fork":
		w.showSession(session.ID)
		if (group.chat.ID != "" || entry.pane != nil && entry.pane.ChatOpen) && agent.ValidSessionID(group.provider, conversation.Key.NativeID) {
			w.forkTerminalConversation(ipc.Control{SessionID: session.ID, TabID: entry.tab.ID,
				Chat: ipc.ChatRequest{ConversationID: conversation.ID, Generation: conversation.Owner.Generation}})
		} else if terminal.pane != nil {
			w.forkTerminalConversation(ipc.Control{SessionID: session.ID, TabID: terminal.tab.ID, PaneID: terminal.pane.ID})
		}
	case "close":
		w.closeConversationEntry(session, entry)
	}
}

func (w *Window) closeConversationEntry(session model.Session, entry conversationTab) {
	w.showSession(session.ID)
	if entry.pane != nil && len(entry.tab.Panes) > 1 {
		w.closePane(entry.pane.ID)
	} else {
		w.closeTab(entry.tab.ID)
	}
}

func (w *Window) conversationStatus(entry conversationTab) statusAppearance {
	if entry.pane != nil {
		return w.appearance(*entry.pane)
	}
	if entry.tab.Kind == model.ChatTab {
		status := w.appearance(model.Pane{ID: entry.tab.ID})
		if status.projectBadge() {
			return status
		}
		if view := w.chats[entry.tab.ConversationID]; view != nil && view.host != nil && view.host.Working {
			return paneAppearance(model.Pane{Status: model.Running}, 0)
		}
		return status
	}
	return w.sessionAppearance(model.Session{Panes: entry.tab.Panes})
}
