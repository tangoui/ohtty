package ipc

import (
	"encoding/json"

	"github.com/tangoui/ohssh/internal/model"
)

type Grid struct {
	Cols, Rows, Width, Height int
}

func (g Grid) Valid() bool {
	return g.Cols >= 2 && g.Cols <= 400 && g.Rows >= 1 && g.Rows <= 200 &&
		g.Width >= 0 && g.Width <= 65535 && g.Height >= 0 && g.Height <= 65535
}

type Start struct {
	Grid   Grid
	Replay bool
}

type HookReport struct {
	Agent                              model.CommandKind
	AgentID, TurnID, Instance, Summary string
	Reason                             model.Reason
	ClearApproval                      bool
}

type Control struct {
	Op        string
	SessionID string          `json:",omitempty"`
	PaneID    string          `json:",omitempty"`
	NodeID    string          `json:",omitempty"`
	StreamID  uint64          `json:",omitempty"`
	Revision  *uint64         `json:",omitempty"`
	Name      string          `json:",omitempty"`
	Dir       string          `json:",omitempty"`
	Command   model.Command   `json:",omitzero"`
	Direction model.Direction `json:",omitempty"`
	Ratio     float64         `json:",omitempty"`
	Grid      Grid            `json:",omitzero"`
	LiveOnly  bool            `json:",omitempty"`
	Settings  model.Settings  `json:",omitzero"`
	Sequence  uint64          `json:",omitempty"`
	Active    bool            `json:",omitempty"`
	Hook      HookReport      `json:",omitzero"`
}

type Result struct {
	SessionID string           `json:",omitempty"`
	PaneID    string           `json:",omitempty"`
	State     *model.State     `json:",omitempty"`
	Error     string           `json:",omitempty"`
	Code      string           `json:",omitempty"`
	Attention *model.Attention `json:",omitempty"`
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
