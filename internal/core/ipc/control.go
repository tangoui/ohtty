package ipc

import (
	"encoding/json"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	"github.com/tangoui/ohtty/internal/core/ssh/auth"
)

type Grid struct {
	Cols, Rows, Width, Height int
}

func (g Grid) Valid() bool {
	return g.Cols >= 2 && g.Cols <= 400 && g.Rows >= 1 && g.Rows <= 200 &&
		g.Width >= 0 && g.Width <= 65535 && g.Height >= 0 && g.Height <= 65535
}

type Start struct {
	Grid        Grid
	Replay      bool
	CleanPrompt bool `json:",omitempty"`
}

type HookReport struct {
	TerminalHost                       model.TerminalHost `json:",omitzero"`
	Agent                              model.CommandKind
	AgentID, TurnID, Instance, Summary string
	Reason                             model.Reason
	ClearApproval                      bool
	ClearAnswer                        bool
	Identity                           bool `json:",omitempty"`
	Prompt                             bool `json:",omitempty"`
	Origin, Event, Startup             string
	ToolUseID                          string
}

type Control struct {
	GitWrite        *GitWriteRequest `json:",omitempty"`
	AIAdmin         *AIAdmin         `json:",omitempty"`
	AIControl       *bool            `json:",omitempty"`
	TerminalPalette *TerminalPalette `json:",omitempty"`
	ForwardRule     model.SSHForward `json:",omitzero"`
	RemoteTool      RemoteTool       `json:",omitzero"`
	SSHImport       []model.SSHHost  `json:",omitempty"`
	SSHHost         model.SSHHost    `json:",omitzero"`
	SSHTOTP         string           `json:",omitempty"`
	FTPSecret       string           `json:",omitempty"`
	SSHSecret       string           `json:",omitempty"`
	SSHAnswers      []string         `json:",omitempty"`
	Op              string
	HostToken       string              `json:",omitempty"`
	SessionID       string              `json:",omitempty"`
	PaneID          string              `json:",omitempty"`
	TabID           string              `json:",omitempty"`
	TabKind         model.TabKind       `json:",omitempty"`
	GroupID         string              `json:",omitempty"`
	IDs             []string            `json:",omitempty"`
	NodeID          string              `json:",omitempty"`
	StreamID        uint64              `json:",omitempty"`
	Revision        *uint64             `json:",omitempty"`
	Name            string              `json:",omitempty"`
	Dir             string              `json:",omitempty"`
	Command         model.Command       `json:",omitzero"`
	Direction       model.Direction     `json:",omitempty"`
	Ratio           float64             `json:",omitempty"`
	Grid            Grid                `json:",omitzero"`
	LiveOnly        bool                `json:",omitempty"`
	Settings        model.Settings      `json:",omitzero"`
	Sequence        uint64              `json:",omitempty"`
	PreserveUnread  bool                `json:",omitempty"`
	Active          bool                `json:",omitempty"`
	Hook            HookReport          `json:",omitzero"`
	Inspect         InspectionRequest   `json:",omitzero"`
	AgentName       agent.ID            `json:",omitempty"`
	AgentProbe      bool                `json:",omitempty"`
	RememberAgent   bool                `json:",omitempty"`
	ToolCleanup     []string            `json:",omitempty"`
	ToolRequest     agent.ToolRequest   `json:",omitzero"`
	ToolPlanID      string              `json:",omitempty"`
	ToolFingerprint string              `json:",omitempty"`
	AgentUpdates    bool                `json:",omitempty"`
	AgentInventory  *AgentInventoryScan `json:",omitempty"`
	Chat            ChatRequest         `json:",omitzero"`
}

type CodexHookDeclaration struct {
	Event, Command, Hash string
}

type Result struct {
	GitMessage           *GitMessageEvent       `json:",omitempty"`
	GitWriteCapabilities uint64                 `json:",omitempty"`
	GitWrite             *GitWriteResult        `json:",omitempty"`
	UpdateProcess        *UpdateProcess         `json:",omitempty"`
	CodexHooks           []CodexHookDeclaration `json:",omitempty"`
	Permissions          *permissions.Snapshot  `json:",omitempty"`
	CodexHookConsent     string                 `json:",omitempty"`
	LegacyPalettePanes   []string               `json:",omitempty"`
	RemoteOutput         *RemoteOutput          `json:",omitempty"`
	Transfers            []FileTransfer         `json:",omitempty"`
	ForwardRules         []model.SSHForward     `json:",omitempty"`
	SSHKnown             []auth.KnownHostEntry  `json:",omitempty"`
	SSH                  *model.SSHStatus       `json:",omitempty"`
	SSHHosts             []model.SSHHost        `json:",omitempty"`
	SSHWarnings          []string               `json:",omitempty"`
	SessionID            string                 `json:",omitempty"`
	PaneID               string                 `json:",omitempty"`
	TabID                string                 `json:",omitempty"`
	State                *model.State           `json:",omitempty"`
	Error                string                 `json:",omitempty"`
	ErrorEnglish         string                 `json:",omitempty"`
	Code                 string                 `json:",omitempty"`
	Attention            *model.Attention       `json:",omitempty"`
	Inspect              *InspectionResult      `json:",omitempty"`
	Host                 *HostState             `json:",omitempty"`
	Agents               []agent.Inventory      `json:",omitempty"`
	Inventory            *AgentInventoryStatus  `json:",omitempty"`
	InventoryScan        *AgentInventoryScan    `json:",omitempty"`
	ToolPlan             *agent.ToolPlan        `json:",omitempty"`
	Chat                 *ChatResult            `json:",omitempty"`
	ChatHost             *ChatHostSnapshot      `json:",omitempty"`
	ToolQueued           bool                   `json:",omitempty"`
	ChatHandoffProblem   string                 `json:",omitempty"`
	ChatAuthRequired     bool                   `json:",omitempty"`
	ChatCandidates       []ChatCandidate        `json:",omitempty"`
	AIConnections        []AIConnection         `json:",omitempty"`
	AIWorkspace          *AIWorkspace           `json:",omitempty"`
}

type UpdateProcess struct {
	PID     int
	Version string
}

type AgentInventoryStatus struct {
	Host           string
	At             time.Time
	Revision       uint64
	Refreshing     bool
	UpdatesChecked bool
	Problem        string `json:",omitempty"`
}

type AgentInventoryUpdate struct {
	AgentInventoryStatus
	Agents []agent.Inventory
}

// AgentInventoryScan carries reusable SSH probe data between the daemon and its PTY host.
type AgentInventoryScan struct {
	LoginPath   string
	LoginPathAt time.Time
	Versions    map[string]string `json:",omitempty"`
}

type HostState struct {
	Instance     string
	PID          int
	HostPID      int
	ProcessKey   string
	CWD, Command string
	Remote       bool
	Exited       bool
	ExitCode     int
}

func Decode(b []byte, dst any) error { return json.Unmarshal(b, dst) }

func Marshal(kind Kind, id, stream, sequence uint64, value any) Frame {
	// All callers use fixed schemas with valid model ratios.
	payload, err := json.Marshal(value)
	if err != nil {
		payload = []byte("null")
	}
	return Frame{Kind: kind, ID: id, Stream: stream, Sequence: sequence, Payload: payload}
}
