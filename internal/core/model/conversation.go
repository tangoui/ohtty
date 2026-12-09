package model

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
)

type ConversationKey struct {
	AgentID   agent.ID
	HostID    string
	ProfileID string
	NativeID  string
}

type ConversationOwner struct {
	Surface    string
	Instance   string
	Generation uint64
}

type Handoff struct {
	ID         string
	SourceTab  string
	SourcePane string
	Target     string
	Stage      string
	Problem    string
}

type Conversation struct {
	Composer             agent.ComposerSelection `json:"composer,omitzero"`
	ComposerRevision     uint64                  `json:"composerRevision,omitempty"`
	ComposerConfirmation uint64                  `json:"composerConfirmation,omitempty"`
	Draft                string                  `json:"draft,omitempty"`
	DraftContext         string                  `json:"draftContext,omitempty"`
	Title                string                  `json:"title,omitempty"`
	AttentionCursor      uint64
	Trusted              bool
	CodexShared          bool `json:"codexShared,omitempty"`
	ChatAuthRequired     bool `json:"chatAuthRequired,omitempty"`
	ID                   string
	Key                  ConversationKey
	CWD                  string
	ParentID             string
	ParentCheckpoint     uint64
	Owner                ConversationOwner
	PendingHandoff       Handoff
}

func ChatTitle(message string) string {
	runes := []rune(strings.Join(strings.Fields(SafeSummary(message)), " "))
	if len(runes) > 16 {
		return string(runes[:16]) + "…"
	}
	return string(runes)
}

func ChatHistoryTitle(events []agent.ChatEvent) string {
	for _, event := range events {
		if event.Role == "user" && (event.Kind == "user" || event.Kind == "message" || event.Kind == "history-message") {
			if title := ChatTitle(event.Text); title != "" {
				return title
			}
		}
	}
	return ""
}

func (s State) validateConversations() error {
	keys := make(map[ConversationKey]bool)
	for id, conversation := range s.Conversations {
		key := conversation.Key
		if _, known := agent.Lookup(key.AgentID); id == "" || conversation.ID != id || !known || key.HostID == "" ||
			key.ProfileID == "" || !filepath.IsAbs(conversation.CWD) {
			return fmt.Errorf("invalid conversation %q", id)
		}
		if key.NativeID != "" {
			if keys[key] {
				return fmt.Errorf("duplicate provider identity for conversation %q", id)
			}
			keys[key] = true
		}
	}
	return nil
}

func (s State) WithoutChats() State {
	if len(s.Conversations) == 0 {
		return s
	}
	s = s.Clone()
	s.Conversations = nil
	for key, event := range s.Attention.Latest {
		session := s.Session(event.SessionID)
		if tab := session.Tab(event.TabID); tab != nil && (tab.Kind == ChatTab || session.Pane(event.PaneID) != nil && session.Pane(event.PaneID).ChatOpen) {
			delete(s.Attention.Latest, key)
		}
	}
	s.Sessions = slices.DeleteFunc(s.Sessions, func(session Session) bool {
		return len(session.Tabs) > 0 && !slices.ContainsFunc(session.Tabs, func(tab Tab) bool { return tab.Kind != ChatTab })
	})
	for i := range s.Sessions {
		session := &s.Sessions[i]
		session.Tabs = slices.DeleteFunc(session.Tabs, func(tab Tab) bool { return tab.Kind == ChatTab })
		if len(session.Tabs) > 0 && session.Tab(session.ActiveTab) == nil {
			session.SelectTab(session.Tabs[0].ID)
		}
		for j := range session.Tabs {
			for k := range session.Tabs[j].Panes {
				session.Tabs[j].Panes[k].ChatOpen = false
			}
		}
		session.ProjectFirstTab()
	}
	return s
}
