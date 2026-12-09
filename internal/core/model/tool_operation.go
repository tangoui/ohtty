package model

import (
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
)

func (c Command) ToolOperationRequest() agent.ToolRequest {
	if c.ToolRequest.Action != "" {
		return c.ToolRequest
	}
	// Older operation tabs persisted the planner's title and tool ID.
	label, _, _ := strings.Cut(c.Text, " ")
	request := agent.ToolRequest{AgentID: c.AgentName}
	switch label {
	case "安装":
		request.Action = "install"
	case "更新":
		request.Action = "update"
	case "卸载":
		request.Action = "uninstall"
	}
	return request
}

func (p Pane) ToolOperationFailed() bool {
	return p.Status == Interrupted || p.Status == Exited && p.ExitCode != 0
}

func (p Pane) CanRerunToolOperation() bool {
	if p.Command.Kind != ToolOperation {
		return false
	}
	action := p.Command.ToolOperationRequest().Action
	return p.ToolOperationFailed() || p.Status == Exited && (action == "install" || action == "update")
}
