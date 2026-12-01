package window

import (
	"slices"
	"testing"

	"github.com/tangoui/ohssh/internal/agent"
	"github.com/tangoui/ohssh/internal/model"
)

func TestAgentPickerGroupsAndSearch(t *testing.T) {
	p := agentPicker{
		scope:  pickerScope{Host: "local"},
		recent: model.AgentLaunchChoice{AgentID: "codex", Surface: "chat"},
		items: []agent.Inventory{
			{Tool: agent.Descriptor{ID: "claude", Name: "Claude Code", Program: "claude"}, GUI: agent.Instance{Path: "/bin/claude"}},
			{Tool: agent.Descriptor{ID: "codex", Name: "Codex", Program: "codex"}, GUI: agent.Instance{Path: "/bin/codex"}},
			{Tool: agent.Descriptor{ID: "copilot", Name: "Copilot CLI", Program: "copilot"}},
		},
	}
	keys := func() []string {
		var result []string
		for _, row := range p.rows("zsh") {
			result = append(result, row.key)
		}
		return result
	}
	if got := keys(); !slices.Equal(got, []string{"codex", "shell", "claude", "uninstalled", "files", "git", "custom"}) {
		t.Fatalf("default rows: %v", got)
	}
	p.query = "co"
	if got := keys(); !slices.Equal(got, []string{"codex", "claude", "copilot"}) {
		t.Fatalf("search rows: %v", got)
	}
}

func TestAgentPickerShortcutsAndDefaults(t *testing.T) {
	state := model.NewState()
	state.Settings.AgentChoices = map[string]model.AgentLaunchChoice{"local": {AgentID: "codex", Surface: "terminal", Model: "gpt-test"}}
	w := Window{state: state}
	if got := w.lastAgentChoice("local"); got.AgentID != "codex" || got.Model != "gpt-test" {
		t.Fatalf("local = %+v", got)
	}
	if got := w.lastAgentChoice("other"); got.AgentID != "shell" || got.Surface != "terminal" {
		t.Fatalf("absent = %+v", got)
	}
}

func TestAgentPickerUnsupported(t *testing.T) {
	inv := []agent.Inventory{{Tool: agent.Descriptor{ID: "qwen-code", Name: "Qwen Code", Program: "qwen"}}}
	rows := pickerMatches(inv, "Qwe")
	if len(rows) != 1 || rows[0].Tool.ID != "qwen-code" || rows[0].Selected().Path != "" {
		t.Fatalf("filtered = %+v", rows)
	}
}
