package window

import (
	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
)

type terminalForm struct {
	tab  model.Tab
	pane *model.Pane
}

type conversationTabGroup struct {
	conversation model.Conversation
	provider     agent.ID
	chat         model.Tab
	terminal     terminalForm
	forms        []terminalForm
	tabIDs       []string
}

type conversationTab struct {
	id         string
	tab        model.Tab
	pane       *model.Pane
	group      *conversationTabGroup
	split      bool
	agentSplit bool
	hiddenForm bool
	children   []conversationTab
}

func (entry conversationTab) members() []string {
	if entry.group != nil && len(entry.group.tabIDs) != 0 {
		return entry.group.tabIDs
	}
	return []string{entry.tab.ID}
}

func (entry conversationTab) shape() string {
	if entry.tab.Kind == model.ChatTab || entry.pane != nil && entry.pane.ChatOpen {
		return i18n.Text("chat.surfaceChat")
	}
	return i18n.Text("chat.surfaceTerminal")
}

func conversationTabs(state model.State, session model.Session, activeTab string) []conversationTab {
	groups := make(map[string]*conversationTabGroup)
	byNative := make(map[model.ConversationKey]model.Conversation)
	byOwner := make(map[string]model.Conversation)
	for _, value := range state.Conversations {
		if value.Key.NativeID == "" {
			continue
		}
		byNative[value.Key] = value
		if value.Owner.Surface == "terminal" {
			byOwner[value.Owner.Instance] = value
		}
	}
	lookup := func(key string, provider agent.ID, value model.Conversation) *conversationTabGroup {
		if groups[key] == nil {
			groups[key] = &conversationTabGroup{conversation: value, provider: provider}
		}
		return groups[key]
	}

	tabs := make(map[string]*conversationTabGroup)
	panes := make(map[string]*conversationTabGroup)
	for _, tab := range session.Tabs {
		if tab.Kind == model.ChatTab {
			value := state.Conversations[tab.ConversationID]
			if value.ID == "" {
				continue
			}
			group := lookup("conversation:"+value.ID, value.Key.AgentID, value)
			if group.chat.ID == "" || tab.ID == activeTab {
				group.chat = tab
			}
			group.tabIDs = append(group.tabIDs, tab.ID)
			tabs[tab.ID] = group
			continue
		}
		if !tab.IsTerminal() || tab.Kind == model.SSHTab || tab.HostID != "" && tab.HostID != "local" {
			continue
		}
		for i := range tab.Panes {
			pane := &tab.Panes[i]
			provider := paneConversationProvider(*pane)
			if pane.ChatOpen {
				provider = state.Conversations[pane.ConversationID].Key.AgentID
			}
			if !agent.SessionSupportFor(provider).Chat {
				continue
			}
			value := state.Conversations[pane.ConversationID]
			if value.ID == "" {
				value = byOwner[pane.ID]
			}
			host := session.HostID
			if host == "" {
				host = "local"
			}
			if value.ID == "" && pane.AgentID != "" && pane.AgentProfile != "" {
				value = byNative[model.ConversationKey{AgentID: provider, HostID: host, ProfileID: pane.AgentProfile, NativeID: pane.AgentID}]
			}
			key := "pane:" + pane.ID
			if exactPaneConversation(value, *pane, provider, host) {
				key = "conversation:" + value.ID
			} else {
				value = model.Conversation{}
			}
			group := lookup(key, provider, value)
			group.forms = append(group.forms, terminalForm{tab: tab, pane: pane})
			panes[pane.ID] = group
			if len(tab.Panes) == 1 {
				group.tabIDs = append(group.tabIDs, tab.ID)
				tabs[tab.ID] = group
			}
		}
	}
	for _, group := range groups {
		for _, candidate := range group.forms {
			current := group.terminal
			if current.pane == nil || candidate.tab.ID == activeTab ||
				(current.tab.ID != activeTab && (candidate.pane.ID == group.conversation.Owner.Instance ||
					current.pane.ID != group.conversation.Owner.Instance && candidate.pane.AgentStartedAt.After(current.pane.AgentStartedAt))) {
				group.terminal = candidate
			}
		}
	}

	seen := make(map[*conversationTabGroup]bool)
	var entries []conversationTab
	for _, tab := range session.Tabs {
		if group := tabs[tab.ID]; group != nil {
			if seen[group] {
				continue
			}
			seen[group] = true
			entry := projectedConversation(group, activeTab)
			if entry.pane == nil || len(entry.tab.Panes) == 1 {
				entries = append(entries, entry)
			}
			continue
		}
		entry := conversationTab{id: tab.ID, tab: tab, split: len(tab.Panes) > 1}
		if entry.split {
			for _, id := range tab.Root.Leaves() {
				pane := session.Pane(id)
				if pane == nil {
					continue
				}
				child := conversationTab{id: pane.ID, tab: tab, pane: pane}
				if group := panes[pane.ID]; group != nil {
					entry.agentSplit = true
					child.hiddenForm = true
					projected := projectedConversation(group, activeTab)
					if projected.tab.ID == tab.ID && projected.pane != nil && projected.pane.ID == pane.ID {
						child = projected
					}
				}
				entry.children = append(entry.children, child)
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

func exactPaneConversation(value model.Conversation, pane model.Pane, provider agent.ID, host string) bool {
	key := value.Key
	if value.ID == "" || key.NativeID == "" || key.AgentID != provider || key.HostID != host ||
		pane.AgentProfile != "" && pane.AgentProfile != key.ProfileID ||
		pane.AgentID != "" && pane.AgentID != key.NativeID {
		return false
	}
	return pane.AgentID == key.NativeID || value.Owner.Surface == "terminal" && value.Owner.Instance == pane.ID
}

func paneConversationProvider(pane model.Pane) agent.ID {
	kind := pane.Agent
	if kind == "" {
		kind = pane.Command.AgentKind()
	}
	return agent.SessionProvider(agent.ID(kind))
}

func projectedConversation(group *conversationTabGroup, active string) conversationTab {
	id := "conversation:" + group.conversation.ID
	if group.conversation.ID == "" {
		id = "pane:" + group.terminal.pane.ID
	}
	entry := conversationTab{id: id, group: group, tab: group.chat}
	terminal := group.terminal
	if terminal.pane != nil && (group.chat.ID == "" ||
		active != group.chat.ID && (active == terminal.tab.ID || group.conversation.Owner.Surface == "terminal")) {
		entry.tab, entry.pane = terminal.tab, terminal.pane
	}
	return entry
}

func (w *Window) conversationEntries(session model.Session) []conversationTab {
	active := session.ActiveTab
	if session.ID == w.view.session {
		active = w.view.tab
	}
	return conversationTabs(w.state, session, active)
}

func (w *Window) conversationTitle(session model.Session, entry conversationTab) string {
	if entry.group != nil {
		chat := entry.group.chat
		if chat.Name != "" {
			return chat.Name
		}
		if title := entry.group.conversation.Title; title != "" {
			return title
		}
		if view := w.chats[entry.group.conversation.ID]; view != nil && view.title != "" {
			return view.title
		}
		for _, form := range entry.group.forms {
			if form.tab.Name != "" && len(form.tab.Panes) == 1 {
				return form.tab.Name
			}
			if form.pane.Name != "" {
				return form.pane.Name
			}
		}
		if chat.ID != "" {
			return w.tabTitle(session, chat)
		}
		if entry.pane != nil && len(entry.tab.Panes) > 1 {
			return paneCaption(session, *entry.pane)
		}
	}
	if entry.agentSplit && entry.tab.Name == "" {
		return i18n.Text("chat.splitTerminal")
	}
	return w.tabTitle(session, entry.tab)
}

func (w *Window) selectConversationEntry(sessionID string, entry conversationTab) {
	w.showSession(sessionID)
	w.selectTab(entry.tab.ID)
	if entry.pane != nil {
		w.setPane(entry.pane.ID)
	}
}

func (w *Window) visibleTabTitles(session model.Session, entries []conversationTab, sidebar bool) map[string]string {
	visible := session
	visible.Tabs = make([]model.Tab, 0, len(entries))
	base := make(map[string]string, len(entries))
	for _, entry := range entries {
		title := w.conversationTitle(session, entry)
		if sidebar && entry.group == nil && !entry.agentSplit {
			title = w.sidebarTabTitle(session, entry.tab)
		}
		tab := entry.tab
		tab.ID = entry.id
		base[tab.ID] = title
		visible.Tabs = append(visible.Tabs, tab)
	}
	return uniqueTabTitles(visible, func(_ model.Session, tab model.Tab) string { return base[tab.ID] })
}
