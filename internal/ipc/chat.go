package ipc

import (
	"github.com/tangoui/ohssh/internal/agent"
	"github.com/tangoui/ohssh/internal/model"
)

type ChatRequest struct {
	ContextOnly    bool
	TabID          string
	Trusted        bool
	ConversationID string
	After          uint64
	Limit          int
	AgentID        agent.ID
	Text           string
	Context        string `json:",omitempty"`
	ClientID       string
	Model          string
	Effort         string
	Generation     uint64
	RequestID      string
	Decision       string
	Answers        map[string][]string
	Images         []string
}

type ChatHostSnapshot struct {
	ProcessKey                  string
	Instance, NativeID, Failure string
	Generation, Cursor          uint64
	PID, HostPID                int
	Working                     bool
	Pending                     []agent.ChatEvent
}

type ChatResult struct {
	Conversation model.Conversation
	Events       []agent.ChatEvent
	Cursor       uint64
	More         bool
}
