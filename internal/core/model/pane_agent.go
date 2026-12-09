package model

import (
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
)

// BrandAgent returns the agent represented by a pane. Explicit launches keep
// their product ID even when a hook reports a shared provider.
func (p Pane) BrandAgent() agent.ID {
	switch p.Command.Kind {
	case AgentTool, ToolOperation:
		if p.Command.AgentName != "" {
			return p.Command.AgentName
		}
	case Claude, Codex:
		return agent.ID(p.Command.Kind)
	}
	if id := agent.ID(p.Agent); id != "" {
		if _, known := agent.Lookup(id); known {
			return id
		}
	}
	for _, program := range []string{p.Foreground, p.RecentProgram} {
		if id := agent.DetectProgram(filepath.Base(program)); id != "" {
			return id
		}
	}
	if p.Command.Kind == Custom {
		if words := strings.Fields(p.Command.Text); len(words) != 0 {
			return agent.DetectProgram(filepath.Base(words[0]))
		}
	}
	return ""
}
