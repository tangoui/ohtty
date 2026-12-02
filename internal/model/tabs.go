package model

import (
	"encoding/json"
	"errors"
	"slices"
)

type TabKind string

const (
	TerminalTab TabKind = "terminal"
	FilesTab    TabKind = "files"
	GitTab      TabKind = "git"
	SSHTab      TabKind = "ssh"
	SFTPTab     TabKind = "sftp"
	ChatTab     TabKind = "chat"
)

type Tab struct {
	HostID         string  `json:"hostId,omitempty"`
	ID             string  `json:"id"`
	Name           string  `json:"name,omitempty"`
	Kind           TabKind `json:"kind"`
	Directory      string  `json:"directory,omitempty"`
	Root           *Node   `json:"root,omitempty"`
	Panes          []Pane  `json:"panes,omitempty"`
	ConversationID string  `json:"conversationId,omitempty"`
}

func (t Tab) IsTerminal() bool {
	return t.Kind == "" || t.Kind == TerminalTab || t.Kind == SSHTab
}

func (s *Session) MigrateTabs() bool {
	changed := false
	if len(s.Tabs) == 0 && s.Root != nil {
		id := s.ID + "-tab"
		s.Tabs = []Tab{{ID: id, Kind: TerminalTab, Root: s.Root, Panes: s.Panes}}
		s.ActiveTab = id
		changed = true
	}
	for i := range s.Tabs {
		if s.Tabs[i].Kind == "" {
			s.Tabs[i].Kind = TerminalTab
			changed = true
		}
	}
	return changed
}

func (s *Session) Tab(id string) *Tab {
	if s == nil {
		return nil
	}
	for i := range s.Tabs {
		if s.Tabs[i].ID == id {
			return &s.Tabs[i]
		}
	}
	return nil
}

func (s *Session) TabForPane(id string) *Tab {
	if s != nil {
		for i := range s.Tabs {
			for _, pane := range s.Tabs[i].Panes {
				if pane.ID == id {
					return &s.Tabs[i]
				}
			}
		}
	}
	return nil
}

// ReplacePane preserves the pane's position and the split proportions.
func (s *Session) ReplacePane(id string, pane Pane) {
	tab := s.TabForPane(id)
	tab.Root.find(id).PaneID = pane.ID
	*s.Pane(id) = pane
	s.ProjectFirstTab()
}

func (s *Session) AllPanes() []Pane {
	if len(s.Tabs) == 0 {
		return s.Panes
	}
	if len(s.Tabs) == 1 {
		return s.Tabs[0].Panes
	}
	var out []Pane
	for _, tab := range s.Tabs {
		out = append(out, tab.Panes...)
	}
	return out
}

func (s *Session) ProjectFirstTab() {
	if len(s.Tabs) != 0 {
		s.Root, s.Panes = nil, nil
		for _, tab := range s.Tabs {
			if tab.IsTerminal() {
				s.Root, s.Panes = tab.Root, tab.Panes
				break
			}
		}
	}
}

func (s *Session) RecentTerminalTab() *Tab {
	if t := s.Tab(s.ActiveTab); t != nil && t.IsTerminal() {
		return t
	}
	if t := s.Tab(s.LastTerminalTab); t != nil && t.IsTerminal() {
		return t
	}
	for i := range s.Tabs {
		if s.Tabs[i].IsTerminal() {
			return &s.Tabs[i]
		}
	}
	return nil
}

func (s *Session) SelectTab(id string) {
	s.ActiveTab = id
	if tab := s.Tab(id); tab != nil && tab.IsTerminal() {
		s.LastTerminalTab = id
	}
}

func (s *Session) CloseTab(id string) (bool, error) {
	i := slices.IndexFunc(s.Tabs, func(tab Tab) bool { return tab.ID == id })
	if i < 0 {
		return false, errors.New("tab no longer exists")
	}
	s.Tabs = slices.Delete(s.Tabs, i, i+1)
	if s.LastTerminalTab == id {
		s.LastTerminalTab = ""
	}
	if len(s.Tabs) == 0 {
		s.Root, s.Panes, s.ActiveTab = nil, nil, ""
		return true, nil
	}
	if s.ActiveTab == id {
		s.SelectTab(s.Tabs[max(0, i-1)].ID)
	}
	s.ProjectFirstTab()
	return false, nil
}

func (s *Session) MoveTab(id, target string) error {
	i := slices.IndexFunc(s.Tabs, func(t Tab) bool { return t.ID == id })
	j := slices.IndexFunc(s.Tabs, func(t Tab) bool { return t.ID == target })
	if i < 0 || j < 0 {
		return errors.New("tab no longer exists")
	}
	tab := s.Tabs[i]
	s.Tabs = slices.Delete(s.Tabs, i, i+1)
	s.Tabs = slices.Insert(s.Tabs, j, tab)
	s.ProjectFirstTab()
	return nil
}

// Serialize the old root and panes only when reading/writing a pre-tab fixture.
func (s Session) MarshalJSON() ([]byte, error) {
	type data Session
	if len(s.Tabs) != 0 {
		s.Root, s.Panes = nil, nil
	}
	return json.Marshal(data(s))
}

func (s *Session) UnmarshalJSON(b []byte) error {
	type data Session
	if err := json.Unmarshal(b, (*data)(s)); err != nil {
		return err
	}
	s.ProjectFirstTab()
	return nil
}

// MoveTabs moves all physical tabs represented by one visible tab together.
// The IDs must follow their current order in the workspace.
func (s *Session) MoveTabs(ids []string, target string) error {
	if len(ids) == 1 {
		return s.MoveTab(ids[0], target)
	}
	source := slices.IndexFunc(s.Tabs, func(tab Tab) bool { return len(ids) > 0 && tab.ID == ids[0] })
	destination := slices.IndexFunc(s.Tabs, func(tab Tab) bool { return tab.ID == target })
	if source < 0 || destination < 0 || slices.Contains(ids, target) {
		return errors.New("tab no longer exists")
	}
	group := make([]Tab, 0, len(ids))
	remaining := make([]Tab, 0, len(s.Tabs))
	for _, tab := range s.Tabs {
		if slices.Contains(ids, tab.ID) {
			group = append(group, tab)
		} else {
			remaining = append(remaining, tab)
		}
	}
	if len(group) != len(ids) {
		return errors.New("tab no longer exists")
	}
	index := slices.IndexFunc(remaining, func(tab Tab) bool { return tab.ID == target })
	if source < destination {
		index++
	}
	s.Tabs = slices.Insert(remaining, index, group...)
	s.ProjectFirstTab()
	return nil
}
