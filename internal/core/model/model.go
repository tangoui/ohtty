package model

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
)

type Direction string

const (
	Across Direction = "across"
	Down   Direction = "down"
)

type CommandKind string

const (
	Shell         CommandKind = "shell"
	Claude        CommandKind = "claude"
	Codex         CommandKind = "codex"
	Custom        CommandKind = "custom"
	AgentTool     CommandKind = "agent"
	ToolOperation CommandKind = "tool-operation"
)

type Status string

const (
	Running     Status = "running"
	Exited      Status = "exited"
	Interrupted Status = "interrupted"
)

type Command struct {
	Kind        CommandKind       `json:"kind"`
	Text        string            `json:"text,omitempty"`
	AgentName   agent.ID          `json:"agentName,omitempty"`
	Model       string            `json:"model,omitempty"`
	Effort      string            `json:"effort,omitempty"`
	OperationID string            `json:"operationId,omitempty"`
	Installer   string            `json:"installer,omitempty"`
	ToolRequest agent.ToolRequest `json:"toolRequest,omitzero"`
}

func (c Command) Valid() bool {
	switch c.Kind {
	case Shell, Claude, Codex:
		return c.Text == ""
	case Custom:
		return strings.TrimSpace(c.Text) != ""
	case AgentTool:
		_, ok := agent.Lookup(c.AgentName)
		return ok && c.Text == ""
	case ToolOperation:
		_, ok := agent.Lookup(c.AgentName)
		return ok && c.OperationID != "" && c.Text != ""
	default:
		return false
	}
}

func (c Command) AgentKind() CommandKind {
	if c.Kind != AgentTool {
		return c.Kind
	}
	if c.AgentName == "claude-agent-teams" {
		return Claude
	}
	return CommandKind(c.AgentName)
}

type Pane struct {
	ViewKind         TabKind     `json:"viewKind,omitempty"`
	LaunchSessionID  string      `json:"launchSessionId,omitempty"`
	ChatOpen         bool        `json:"chatOpen,omitempty"`
	ForkedFrom       string      `json:"forkedFrom,omitempty"`
	AgentProfile     string      `json:"agentProfile,omitempty"`
	AgentDirectory   string      `json:"agentDirectory,omitempty"`
	AgentStartedAt   time.Time   `json:"agentStartedAt,omitzero"`
	AgentStoppedAt   time.Time   `json:"agentStoppedAt,omitzero"`
	ConversationID   string      `json:"conversationId,omitempty"`
	ID               string      `json:"id"`
	Name             string      `json:"name,omitempty"`
	Command          Command     `json:"command"`
	Status           Status      `json:"status"`
	LastCommand      string      `json:"lastCommand"`
	Foreground       string      `json:"foreground,omitempty"`
	RecentProgram    string      `json:"recentProgram,omitempty"`
	LastActivity     time.Time   `json:"lastActivity,omitzero"`
	ExitCode         int         `json:"exitCode,omitempty"`
	Agent            CommandKind `json:"agent,omitempty"`
	AgentID          string      `json:"agentId,omitempty"`
	CurrentDir       string      `json:"currentDir,omitempty"`
	CurrentDirRemote bool        `json:"currentDirRemote,omitempty"`
	InterruptedAt    time.Time   `json:"interruptedAt,omitzero"`
	RecoveryPaused   bool        `json:"recoveryPaused,omitempty"`
	// Working is set while the pane's agent is in the middle of a turn: from
	// a submitted prompt (or its busy line on screen) until it finishes,
	// asks, fails or goes quiet without the busy line.
	Working bool `json:"working,omitempty"`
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
	ID              string `json:"id"`
	Name            string `json:"name"`
	HostID          string `json:"hostId"`
	Dir             string `json:"dir"`
	Root            *Node  `json:"root,omitempty"`
	Panes           []Pane `json:"panes,omitempty"`
	NameMode        string `json:"nameMode,omitempty"`
	Tabs            []Tab  `json:"tabs,omitempty"`
	ActiveTab       string `json:"activeTab,omitempty"`
	LastTerminalTab string `json:"lastTerminalTab,omitempty"`
	GroupID         string `json:"groupId,omitempty"`
	FileRoot        string `json:"fileRoot,omitempty"`
}

type AgentHookMode string

const (
	AgentHooksGlobal    AgentHookMode = "global"
	AgentHooksPerLaunch AgentHookMode = "per-launch"
)

type NewTabAction string

const (
	NewTabShell  NewTabAction = "shell"
	NewTabPicker NewTabAction = "picker"
	NewTabRepeat NewTabAction = "repeat"
)

type GitCommitAISettings struct {
	Provider agent.ID `json:"provider,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
}

type Settings struct {
	FilesAIMarks     *bool                              `json:"filesAIMarks,omitempty"`
	GitCommitAI      GitCommitAISettings                `json:"gitCommitAI,omitzero"`
	AIConfirmSame    bool                               `json:"aiConfirmSame,omitempty"`
	AIDenyCross      bool                               `json:"aiDenyCross,omitempty"`
	Language         i18n.Language                      `json:"language,omitempty"`
	AIControl        bool                               `json:"aiControl,omitempty"`
	NewTabAction     NewTabAction                       `json:"newTabAction,omitempty"`
	ChatComposers    map[string]agent.ComposerSelection `json:"chatComposers,omitempty"`
	AgentHookMode    AgentHookMode                      `json:"agentHookMode,omitempty"`
	CodexHookConsent string                             `json:"codexHookConsent,omitempty"`
	AgentPaths       map[agent.ID]string                `json:"agentPaths,omitempty"`
	AgentChoices     map[string]AgentLaunchChoice       `json:"agentChoices,omitempty"`
	DisableHistory   bool                               `json:"disableTerminalHistory,omitempty"`
	RestoreCommands  string                             `json:"restoreCommands,omitempty"`
	ExcludeRestore   []string                           `json:"excludeRestore,omitempty"`
	HistoryEpoch     uint64                             `json:"terminalHistoryEpoch,omitempty"`
	StartAtLogin     bool                               `json:"startAtLogin"`
	Notifications    NotificationSettings               `json:"notifications,omitzero"`
	Recents          []string                           `json:"recentDirectories,omitempty"`
	DefaultDir       string                             `json:"defaultDirectory,omitempty"`
}

func (s Settings) FileAIMarksEnabled() bool {
	return s.FilesAIMarks == nil || *s.FilesAIMarks
}

func (s Settings) NewTabBehavior() NewTabAction {
	switch s.NewTabAction {
	case NewTabPicker, NewTabRepeat:
		return s.NewTabAction
	default:
		return NewTabShell
	}
}

func (s Settings) HookMode() AgentHookMode {
	if s.AgentHookMode == AgentHooksPerLaunch {
		return AgentHooksPerLaunch
	}
	return AgentHooksGlobal
}

type AgentLaunchChoice struct {
	AgentID agent.ID `json:"agentId"`
	Surface string   `json:"surface"`
	Model   string   `json:"model,omitempty"`
	Effort  string   `json:"effort,omitempty"`
}

type State struct {
	SSHHosts      []SSHHost               `json:"sshHosts,omitempty"`
	SchemaVersion int                     `json:"schemaVersion"`
	Revision      uint64                  `json:"revision"`
	Settings      Settings                `json:"settings"`
	Sessions      []Session               `json:"sessions"`
	Groups        []Group                 `json:"groups,omitempty"`
	Attention     Attention               `json:"attention,omitzero"`
	Conversations map[string]Conversation `json:"conversations,omitempty"`
}

func NewState() State {
	return State{SchemaVersion: 1, Settings: Settings{StartAtLogin: true, AgentHookMode: AgentHooksPerLaunch}}
}

func (s State) Clone() State {
	if s.Settings.FilesAIMarks != nil {
		s.Settings.FilesAIMarks = new(*s.Settings.FilesAIMarks)
	}
	s.SSHHosts = slices.Clone(s.SSHHosts)
	for i := range s.SSHHosts {
		s.SSHHosts[i].ForwardRules = slices.Clone(s.SSHHosts[i].ForwardRules)
		if files := s.SSHHosts[i].FileTransfer; files != nil {
			s.SSHHosts[i].FileTransfer = new(*files)
		}
	}
	s.Conversations = maps.Clone(s.Conversations)
	s.Attention = s.Attention.Clone()
	s.Settings.AgentChoices = maps.Clone(s.Settings.AgentChoices)
	s.Settings.ChatComposers = maps.Clone(s.Settings.ChatComposers)
	s.Settings.AgentPaths = maps.Clone(s.Settings.AgentPaths)
	s.Settings.Notifications = s.Settings.Notifications.clone()
	s.Settings.Recents = slices.Clone(s.Settings.Recents)
	s.Settings.ExcludeRestore = slices.Clone(s.Settings.ExcludeRestore)
	s.Sessions = slices.Clone(s.Sessions)
	s.Groups = slices.Clone(s.Groups)
	for i := range s.Sessions {
		session := &s.Sessions[i]
		if len(session.Tabs) == 0 {
			session.Root = session.Root.clone()
			session.Panes = slices.Clone(session.Panes)
			continue
		}
		session.Tabs = slices.Clone(session.Tabs)
		for j := range session.Tabs {
			tab := &session.Tabs[j]
			tab.Root = tab.Root.clone()
			tab.Panes = slices.Clone(tab.Panes)
		}
		session.ProjectFirstTab()
	}
	return s
}

func (s *State) MarkInterrupted() bool {
	changed := false
	now := time.Now()
	for i := range s.Sessions {
		session := &s.Sessions[i]
		for _, old := range session.AllPanes() {
			pane := session.Pane(old.ID)
			if pane.Status == Running {
				pane.Status = Interrupted
				pane.Foreground = ""
				pane.InterruptedAt = now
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
	if s == nil {
		return nil
	}
	if len(s.Tabs) != 0 {
		if tab := s.TabForPane(id); tab != nil {
			for i := range tab.Panes {
				if tab.Panes[i].ID == id {
					return &tab.Panes[i]
				}
			}
		}
		return nil
	}
	for i := range s.Panes {
		if s.Panes[i].ID == id {
			return &s.Panes[i]
		}
	}
	return nil
}

func (s Session) Status() Status {
	status := Exited
	for _, pane := range s.AllPanes() {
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
	if err := s.validateConversations(); err != nil {
		return err
	}
	ids := make(map[string]bool)
	for _, host := range s.SSHHosts {
		if !addID(ids, host.ID) || host.Validate() != nil || host.JumpID != "" && s.SSHHost(host.JumpID) == nil {
			return errors.New("invalid SSH host profile")
		}
	}
	for i, group := range s.Groups {
		if !addID(ids, group.ID) || group.ID == Ungrouped || group.Order != i || strings.TrimSpace(group.Name) == "" {
			return fmt.Errorf("invalid group %q", group.ID)
		}
	}
	for _, session := range s.Sessions {
		if !addID(ids, session.ID) || strings.TrimSpace(session.Name) == "" || session.HostID != "local" || !filepath.IsAbs(session.Dir) {
			return fmt.Errorf("invalid session %q", session.ID)
		}
		if session.GroupID != "" && session.GroupID != Ungrouped && s.Group(session.GroupID) == nil {
			return fmt.Errorf("unknown session group %q", session.GroupID)
		}
		tabs := session.Tabs
		if len(tabs) == 0 {
			tabs = []Tab{{Root: session.Root, Panes: session.Panes}}
		} else if session.Tab(session.ActiveTab) == nil {
			return fmt.Errorf("invalid layout for session %q", session.ID)
		}
		for _, tab := range tabs {
			if len(session.Tabs) != 0 && !addID(ids, tab.ID) {
				return fmt.Errorf("invalid tab %q", tab.ID)
			}
			if tab.HostID != "" && s.SSHHost(tab.HostID) == nil || tab.Kind == SSHTab && tab.HostID == "" || tab.Kind == SFTPTab && tab.HostID == "" {
				return errors.New("SSH tab has no host")
			}
			if !tab.IsTerminal() {
				if tab.Kind == ChatTab {
					conversation, exists := s.Conversations[tab.ConversationID]
					if !exists || conversation.Key.HostID != session.HostID || tab.Root != nil || len(tab.Panes) != 0 {
						return fmt.Errorf("invalid chat tab %q", tab.ID)
					}
					continue
				}
				local := tab.HostID == "" && (tab.Kind == FilesTab || tab.Kind == GitTab) && filepath.IsAbs(tab.Directory)
				remote := tab.HostID != "" && (tab.Kind == SFTPTab || tab.Kind == GitTab) && strings.HasPrefix(tab.Directory, "/")
				if !local && !remote || tab.Root != nil || len(tab.Panes) != 0 {
					return fmt.Errorf("invalid inspection tab %q", tab.ID)
				}
				continue
			}
			leaves := make(map[string]bool)
			if !tab.Root.validate(ids, leaves, 0) || len(leaves) != len(tab.Panes) {
				return fmt.Errorf("invalid layout for session %q", session.ID)
			}
			for _, pane := range tab.Panes {
				if !leaves[pane.ID] || !pane.Command.Valid() || (pane.Status != Running && pane.Status != Exited && pane.Status != Interrupted) {
					return fmt.Errorf("invalid pane %q", pane.ID)
				}
				delete(leaves, pane.ID)
			}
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

func validRatio(ratio float64) bool   { return ratio > 0 && ratio < 1 }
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
	return s.SplitAt(targetID, branchID, direction, pane, false)
}

func (s *Session) SplitAt(targetID, branchID string, direction Direction, pane Pane, before bool) error {
	if len(s.Tabs) != 0 {
		tab := s.TabForPane(targetID)
		if tab == nil {
			return errors.New("pane no longer exists")
		}
		layout := Session{Root: tab.Root, Panes: tab.Panes}
		err := layout.SplitAt(targetID, branchID, direction, pane, before)
		tab.Root, tab.Panes = layout.Root, layout.Panes
		s.ProjectFirstTab()
		return err
	}
	target := s.Root.find(targetID)
	if target == nil || target.PaneID == "" {
		return errors.New("pane no longer exists")
	}
	if !validDirection(direction) || branchID == "" || pane.ID == "" || branchID == pane.ID || s.Root.find(branchID) != nil || s.Root.find(pane.ID) != nil {
		return errors.New("invalid split")
	}
	*target = Node{ID: branchID, Direction: direction, Ratio: .5, First: &Node{PaneID: targetID}, Second: &Node{PaneID: pane.ID}}
	if before {
		target.First, target.Second = target.Second, target.First
	}
	s.Panes = append(s.Panes, pane)
	return nil
}

func (s *Session) ClosePane(id string) (empty bool, err error) {
	if len(s.Tabs) != 0 {
		tab := s.TabForPane(id)
		if tab == nil {
			return false, errors.New("pane no longer exists")
		}
		layout := Session{Root: tab.Root, Panes: tab.Panes}
		empty, err := layout.ClosePane(id)
		if err != nil {
			return false, err
		}
		tab.Root, tab.Panes = layout.Root, layout.Panes
		if empty {
			return s.CloseTab(tab.ID)
		}
		s.ProjectFirstTab()
		return false, nil
	}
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
	for _, tab := range s.Tabs {
		if node := tab.Root.find(id); node != nil {
			n = node
			break
		}
	}
	if !validRatio(ratio) || n == nil || n.ID != id {
		return errors.New("invalid split size")
	}
	n.Ratio = ratio
	return nil
}
