package ipc

import (
	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/model"
	"time"
)

type ChatRequest struct {
	VerifyReleaseIdentity bool                     `json:",omitempty"`
	Composer              *agent.ComposerSelection `json:",omitempty"`
	ComposerRevision      uint64                   `json:",omitempty"`
	ComposerConfirmed     bool                     `json:",omitempty"`
	ContextOnly           bool
	TabID                 string
	PaneID                string `json:",omitempty"`
	Trusted               bool
	DeferTrust            bool   `json:",omitempty"`
	Takeover              bool   `json:",omitempty"`
	NativeID              string `json:",omitempty"`
	ConversationID        string
	After                 uint64
	TerminalAfter         uint64 `json:",omitempty"`
	Limit                 int
	AgentID               agent.ID
	Text                  string
	Context               string `json:",omitempty"`
	ClientID              string
	Model                 string
	Effort                string
	Generation            uint64
	RequestID             string
	Decision              string
	Answers               map[string][]string
	Images                []string
}

type ChatCandidate struct {
	ID, Title string
	Updated   time.Time
}

type ChatHostSnapshot struct {
	ClaudeBypassReady           bool                 `json:",omitempty"`
	Composer                    *agent.ComposerState `json:",omitempty"`
	ProcessKey                  string
	Instance, NativeID, Failure string
	Generation, Cursor          uint64
	PID, HostPID                int
	Working                     bool
	SharedServer                bool `json:",omitempty"`
	Pending                     []agent.ChatEvent
}

type ChatResult struct {
	Conversation    model.Conversation
	Events          []agent.ChatEvent
	Cursor          uint64
	More            bool
	TerminalEvents  []agent.ChatEvent `json:",omitempty"`
	TerminalMore    bool              `json:",omitempty"`
	TerminalProblem string            `json:",omitempty"`
}
