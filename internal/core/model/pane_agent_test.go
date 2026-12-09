package model

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
)

func TestPaneBrandAgent(t *testing.T) {
	tests := []struct {
		name string
		pane Pane
		want agent.ID
	}{
		{"explicit alias wins over normalized hook", Pane{Command: Command{Kind: AgentTool, AgentName: "claude-agent-teams"}, Agent: Claude}, "claude-agent-teams"},
		{"non-chat agent", Pane{Command: Command{Kind: AgentTool, AgentName: "omp"}}, "omp"},
		{"legacy command", Pane{Command: Command{Kind: Codex}}, "codex"},
		{"hook agent", Pane{Command: Command{Kind: Shell}, Agent: "qwen-code"}, "qwen-code"},
		{"foreground alias", Pane{Command: Command{Kind: Shell}, Foreground: "cbc"}, "codebuddy"},
		{"foreground agent beats recent agent", Pane{Command: Command{Kind: Shell}, Foreground: "pi", RecentProgram: "codex"}, "pi"},
		{"unidentified shell", Pane{Command: Command{Kind: Shell}, RecentProgram: "git"}, ""},
		{"custom command", Pane{Command: Command{Kind: Custom, Text: "/opt/bin/cursor-agent --help"}}, "cursor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.pane.BrandAgent(); got != tt.want {
				t.Errorf("BrandAgent() = %q, want %q", got, tt.want)
			}
		})
	}
}
