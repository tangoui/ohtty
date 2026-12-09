package window

import (
	"slices"
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

func TestAgentInventoryUpdatesOpenPickerInPlace(t *testing.T) {
	w := Window{agentPicker: agentPicker{
		open: true, loading: true, selected: "codex", query: "co",
		scope: pickerScope{Host: "local"}, choice: model.AgentLaunchChoice{AgentID: "codex", Surface: "chat"},
	}}
	rows := []agent.Inventory{{Tool: agent.Descriptor{ID: "codex"}, GUI: agent.Instance{Path: "/bin/codex"}}}
	w.updateAgentInventory(ipc.AgentInventoryUpdate{
		AgentInventoryStatus: ipc.AgentInventoryStatus{Host: "local", Revision: 2}, Agents: rows,
	})
	w.updateAgentInventory(ipc.AgentInventoryUpdate{
		AgentInventoryStatus: ipc.AgentInventoryStatus{Host: "local", Revision: 1, Refreshing: true},
	})
	w.updateAgentInventory(ipc.AgentInventoryUpdate{
		AgentInventoryStatus: ipc.AgentInventoryStatus{Host: "remote", Revision: 3, Refreshing: true},
	})
	p := w.agentPicker
	if !p.open || p.loading || len(p.items) != 1 || p.selected != "codex" || p.query != "co" || p.choice.Surface != "chat" {
		t.Fatalf("picker lost its state during refresh: %+v", p)
	}
	if len(w.agentTools.rows) != 1 {
		t.Fatalf("AI Tools did not receive the inventory: %+v", w.agentTools.rows)
	}
}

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
		for _, row := range p.rows("zsh", nil, false, false) {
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

func TestAgentPickerSSHRows(t *testing.T) {
	hosts := []model.SSHHost{{ID: "staging", Name: "Staging box", User: "alice", Host: "example.test"}}
	p := agentPicker{scope: pickerScope{Host: "local"}}
	if !slices.ContainsFunc(p.rows("zsh", hosts, true, true), func(row agentPickerRow) bool { return row.key == "ssh-hosts" && row.group == pickerOtherGroup }) {
		t.Fatal("missing SSH entry in the Other section")
	}
	p.query = "STAGING"
	rows := p.rows("zsh", hosts, true, true)
	if len(rows) != 1 || rows[0].sshHost != "staging" || rows[0].label != "SSH · Staging box" || rows[0].detail != "alice@example.test" {
		t.Fatalf("SSH search results = %+v", rows)
	}
	p.query, p.scope.Host = "", "staging"
	rows = p.rows("zsh", hosts, true, true)
	for _, key := range []string{"remote-files", "remote-git"} {
		if !slices.ContainsFunc(rows, func(row agentPickerRow) bool { return row.key == key }) {
			t.Fatalf("remote scope missing %s", key)
		}
	}
	if slices.ContainsFunc(p.rows("zsh", hosts, true, false), func(row agentPickerRow) bool { return row.key == "remote-files" || row.key == "remote-git" }) {
		t.Fatal("remote inspection rows require daemon support")
	}
}

func TestAgentPickerSSHOpensAddHostWhenEmpty(t *testing.T) {
	w := Window{agentPicker: agentPicker{open: true}}
	w.activatePickerRow(&w.agentPicker, agentPickerRow{key: "ssh-hosts"}, false)
	if w.agentPicker.open || !w.settingsOpen || w.settingsSection != hostsSection || !w.sshForm.open || w.sshForm.host.ID != "" {
		t.Fatal("SSH entry did not open the Add Host drawer")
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
