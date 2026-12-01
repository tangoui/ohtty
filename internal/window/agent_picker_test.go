package window

import (
	"slices"
	"testing"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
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

func TestAgentPickerInventoryLoadingLayout(t *testing.T) {
	w := Window{agentPicker: agentPicker{open: true, loading: true, scope: pickerScope{Host: "local"}, selected: "shell"}}
	driver := ui.NewDriver(w.renderAgentPicker, ui.DriverOptions{Width: 960, Height: 600, ReduceMotion: true, Accessibility: true})
	driver.Frame()
	rows := driver.A11yFindAll(a11y.RoleStatus, "Agent 检测占位")
	if len(rows) != 3 {
		t.Fatalf("loading rows = %d, want 3", len(rows))
	}
	for _, row := range rows {
		if row.Bounds.H != 36 {
			t.Fatalf("loading row height = %v, want 36", row.Bounds.H)
		}
	}
	w.agentPicker.items = []agent.Inventory{{Tool: agent.Descriptor{ID: "codex", Name: "Codex"}, GUI: agent.Instance{Path: "/opt/bin/codex", Version: "1.2.3"}}}
	driver.Frame()
	if _, ok := driver.A11yFind(a11y.RoleButton, "Codex"); !ok || len(driver.A11yFindAll(a11y.RoleStatus, "Agent 检测占位")) != 0 {
		t.Fatal("background refresh hid the cached Agent")
	}
	w.agentPicker.loading, w.agentPicker.inventoryError = false, "检测超时"
	driver.Frame()
	if _, ok := driver.A11yFind(a11y.RoleButton, "重试"); !ok {
		t.Fatal("detection failure has no retry action")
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
