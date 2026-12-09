package model

import (
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
)

func composerScope(key ConversationKey) string {
	return strings.Join([]string{key.HostID, key.ProfileID, string(key.AgentID)}, "/")
}

func (s *State) RememberComposer(key ConversationKey, selection agent.ComposerSelection) {
	if s.Settings.ChatComposers == nil {
		s.Settings.ChatComposers = make(map[string]agent.ComposerSelection)
	}
	s.Settings.ChatComposers[composerScope(key)] = selection
}

func (s State) InitialComposer(key ConversationKey, parent string) agent.ComposerSelection {
	if parent != "" {
		return s.Conversations[parent].Composer
	}
	return s.Settings.ChatComposers[composerScope(key)]
}
