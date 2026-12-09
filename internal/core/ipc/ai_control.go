package ipc

import (
	"encoding/json"
	"time"
)

type AIHint struct {
	Session string `json:"session,omitempty"`
	Pane    string `json:"pane,omitempty"`
}

func AIHello(hint AIHint) Hello {
	return Hello{Min: 2, Max: 2, Capabilities: AIControlV1, AI: &hint}
}

type AICall struct {
	Method string          `json:"method"`
	Tool   string          `json:"tool,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
	URI    string          `json:"uri,omitempty"`
	Cancel uint64          `json:"cancel,omitempty"`
}

type AIResult struct {
	Data    json.RawMessage `json:"data,omitempty"`
	Code    string          `json:"code,omitempty"`
	Message string          `json:"message,omitempty"`
}

const AIExternalName = "external"

type AIConnection struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	External    bool   `json:"external"`
	SharedCodex bool   `json:"sharedCodex,omitempty"`
	CanGrant    bool   `json:"canGrant,omitempty"`
	Granted     bool   `json:"granted,omitempty"`
}

type AIAdmin struct {
	ConfirmSame *bool
	DenyCross   *bool
	Client      string
	Grant       *bool
	Request     string
	Decision    string
	Revoke      string
}

type AIApproval struct {
	ID, Source, Tool, Session, Tab, Pane, Target, ProductionHost string
	Detail, Directory                                            string
	SessionGrant                                                 bool
	Expires                                                      time.Time
}

type AIActivity struct {
	Session, Pane, Source string
	Until                 time.Time
}

type AIGrant struct {
	ID, Source, Target string
}

type AIAuditEntry struct {
	At                            time.Time
	Source, Tool, Target, Outcome string
	SourceID                      string `json:",omitempty"`
	Bytes                         int    `json:",omitempty"`
}

type AIFocus struct {
	Sequence           uint64
	Session, Tab, Pane string
}

type AIWorkspace struct {
	Approvals []AIApproval
	Activity  []AIActivity
	Grants    []AIGrant
	Audit     []AIAuditEntry
	Focus     AIFocus
}

type AIUpdate struct {
	URI         string `json:"uri,omitempty"`
	ListChanged bool   `json:"listChanged,omitempty"`
}
