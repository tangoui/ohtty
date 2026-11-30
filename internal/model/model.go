package model

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

type Direction string

const (
	Across Direction = "across"
	Down   Direction = "down"
)

type CommandKind string

const (
	Shell  CommandKind = "shell"
	Claude CommandKind = "claude"
	Codex  CommandKind = "codex"
	Custom CommandKind = "custom"
)

type Status string

const (
	Running     Status = "running"
	Exited      Status = "exited"
	Interrupted Status = "interrupted"
)

type Command struct {
	Kind CommandKind `json:"kind"`
	Text string      `json:"text,omitempty"`
}

func (c Command) Valid() bool {
	switch c.Kind {
	case Shell, Claude, Codex:
		return c.Text == ""
	case Custom:
		return strings.TrimSpace(c.Text) != ""
	default:
		return false
	}
}

type Pane struct {
	ID          string      `json:"id"`
	Command     Command     `json:"command"`
	Status      Status      `json:"status"`
	LastCommand string      `json:"lastCommand"`
	ExitCode    int         `json:"exitCode,omitempty"`
	Agent       CommandKind `json:"agent,omitempty"`
	AgentID     string      `json:"agentId,omitempty"`
	CurrentDir  string      `json:"currentDir,omitempty"`
}

type Node struct {
	PaneID    string    `json:"paneId,omitempty"`
	ID        string    `json:"id,omitempty"`
	Direction Direction `json:"direction,omitempty"`
	Ratio     float64   `json:"ratio,omitempty"`
	First     *Node     `json:"first,omitempty"`
	Second    *Node     `json:"second,omitempty"`
}

type Session struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	HostID string `json:"hostId"`
	Dir    string `json:"dir"`
	Root   *Node  `json:"root"`
	Panes  []Pane `json:"panes"`
}

type Settings struct {
	StartAtLogin  bool                 `json:"startAtLogin"`
	Notifications NotificationSettings `json:"notifications,omitzero"`
	Recents       []string             `json:"recentDirectories,omitempty"`
	DefaultDir    string               `json:"defaultDirectory,omitempty"`
}

type State struct {
	SchemaVersion int       `json:"schemaVersion"`
	Revision      uint64    `json:"revision"`
	Settings      Settings  `json:"settings"`
	Sessions      []Session `json:"sessions"`
	Attention     Attention `json:"attention,omitzero"`
}

func NewState() State {
	return State{SchemaVersion: 1, Settings: Settings{StartAtLogin: true}}
}

func (s State) Clone() State {
	s.Attention = s.Attention.Clone()
	s.Settings.Notifications = s.Settings.Notifications.clone()
	s.Settings.Recents = slices.Clone(s.Settings.Recents)
	s.Sessions = slices.Clone(s.Sessions)
	for i := range s.Sessions {
		s.Sessions[i].Root = s.Sessions[i].Root.clone()
		s.Sessions[i].Panes = slices.Clone(s.Sessions[i].Panes)
	}
	return s
}

func (s *State) MarkInterrupted() bool {
	changed := false
	for i := range s.Sessions {
		for j := range s.Sessions[i].Panes {
			pane := &s.Sessions[i].Panes[j]
			if pane.Status == Running {
				pane.Status = Interrupted
				changed = true
			}
		}
	}
	return changed
}

func (s *State) Session(id string) *Session {
	for i := range s.Sessions {
		if s.Sessions[i].ID == id {
			return &s.Sessions[i]
		}
	}
	return nil
}

func (s *Session) Pane(id string) *Pane {
	for i := range s.Panes {
		if s.Panes[i].ID == id {
			return &s.Panes[i]
		}
	}
	return nil
}

func (s Session) Status() Status {
	status := Exited
	for _, pane := range s.Panes {
		switch pane.Status {
		case Running:
			return Running
		case Interrupted:
			status = Interrupted
		}
	}
	return status
}

func (s State) Validate() error {
	if s.SchemaVersion != 1 {
		return fmt.Errorf("unsupported state schema %d", s.SchemaVersion)
	}
	ids := make(map[string]bool)
	for _, session := range s.Sessions {
		if !addID(ids, session.ID) || strings.TrimSpace(session.Name) == "" || session.HostID != "local" || !filepath.IsAbs(session.Dir) {
			return fmt.Errorf("invalid session %q", session.ID)
		}
		leaves := make(map[string]bool)
		if !session.Root.validate(ids, leaves, 0) || len(leaves) != len(session.Panes) {
			return fmt.Errorf("invalid layout for session %q", session.ID)
		}
		for _, pane := range session.Panes {
			if !leaves[pane.ID] || !pane.Command.Valid() || (pane.Status != Running && pane.Status != Exited && pane.Status != Interrupted) {
				return fmt.Errorf("invalid pane %q", pane.ID)
			}
			delete(leaves, pane.ID)
		}
	}
	return nil
}

func addID(ids map[string]bool, id string) bool {
	if id == "" || ids[id] {
		return false
	}
	ids[id] = true
	return true
}

func validRatio(ratio float64) bool   { return ratio >= .1 && ratio <= .9 }
func validDirection(d Direction) bool { return d == Across || d == Down }

func (n *Node) validate(ids, leaves map[string]bool, depth int) bool {
	if n == nil || depth > 64 {
		return false
	}
	if n.PaneID != "" {
		leaves[n.PaneID] = true
		return n.ID == "" && n.Direction == "" && n.Ratio == 0 && n.First == nil && n.Second == nil && addID(ids, n.PaneID)
	}
	return addID(ids, n.ID) && validDirection(n.Direction) && validRatio(n.Ratio) &&
		n.First.validate(ids, leaves, depth+1) && n.Second.validate(ids, leaves, depth+1)
}

func (n *Node) clone() *Node {
	if n == nil {
		return nil
	}
	copy := *n
	copy.First, copy.Second = n.First.clone(), n.Second.clone()
	return &copy
}

func (n *Node) Leaves() []string {
	return n.appendLeaves(nil)
}

func (n *Node) appendLeaves(out []string) []string {
	if n == nil {
		return out
	}
	if n.PaneID != "" {
		return append(out, n.PaneID)
	}
	return n.Second.appendLeaves(n.First.appendLeaves(out))
}

func (n *Node) find(id string) *Node {
	if n == nil || id == "" {
		return nil
	}
	if n.ID == id || n.PaneID == id {
		return n
	}
	if found := n.First.find(id); found != nil {
		return found
	}
	return n.Second.find(id)
}

func (s *Session) Split(targetID, branchID string, direction Direction, pane Pane) error {
	target := s.Root.find(targetID)
	if target == nil || target.PaneID == "" {
		return errors.New("pane no longer exists")
	}
	if !validDirection(direction) || branchID == "" || pane.ID == "" || branchID == pane.ID || s.Root.find(branchID) != nil || s.Root.find(pane.ID) != nil {
		return errors.New("invalid split")
	}
	*target = Node{ID: branchID, Direction: direction, Ratio: .5, First: &Node{PaneID: targetID}, Second: &Node{PaneID: pane.ID}}
	s.Panes = append(s.Panes, pane)
	return nil
}

func (s *Session) ClosePane(id string) (empty bool, err error) {
	index := slices.IndexFunc(s.Panes, func(p Pane) bool { return p.ID == id })
	if index < 0 {
		return false, errors.New("pane no longer exists")
	}
	s.Root = s.Root.remove(id)
	s.Panes = slices.Delete(s.Panes, index, index+1)
	return s.Root == nil, nil
}

func (n *Node) remove(id string) *Node {
	if n == nil || n.PaneID == id {
		return nil
	}
	if n.PaneID != "" {
		return n
	}
	n.First, n.Second = n.First.remove(id), n.Second.remove(id)
	if n.First == nil {
		return n.Second
	}
	if n.Second == nil {
		return n.First
	}
	return n
}

func (s *Session) ResizeSplit(id string, ratio float64) error {
	n := s.Root.find(id)
	if !validRatio(ratio) || n == nil || n.ID != id {
		return errors.New("invalid split size")
	}
	n.Ratio = ratio
	return nil
}
