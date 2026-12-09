package hookconfig

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestAgentHookInstallAndRemove(t *testing.T) {
	for _, tc := range []struct {
		agent, file, original string
		installed             []string
	}{
		{"qwen", ".qwen/settings.json", "{\n // preserve this comment\n \"hooks\": {\"Stop\": [{\"hooks\": [{\"type\":\"command\", \"command\":\"existing\"}]}]},\n}\n",
			[]string{"\"PermissionRequest\"", "\"Notification\"", "\"StopFailure\"", "\"UserPromptSubmit\"", "notify qwen-code", "existing", "preserve this comment"}},
		{"gemini", ".gemini/settings.json", "{\n // preserve this comment\n \"general\": {\"vimMode\": true},\n \"hooks\": {\"AfterAgent\": [{\"hooks\": [{\"type\":\"command\", \"command\":\"existing\"}]}]},\n}\n",
			[]string{"\"AfterAgent\"", "\"Notification\"", "\"AfterTool\"", "\"BeforeAgent\"", "notify gemini", "existing", "vimMode", "preserve this comment"}},
		{"copilot", ".copilot/hooks/ohtty-attention.json", "", []string{"\"Stop\"", "\"Notification\"", "\"PostToolUse\"", "\"ErrorOccurred\"", "\"exec\"", "\"copilot\""}},
		{"cursor", ".cursor/hooks.json", "{\n \"version\": 1,\n \"hooks\": {\"stop\": [{\"command\": \"existing\"}]}\n}\n// preserve this comment\n",
			[]string{"\"sessionStart\"", "notify cursor", "\"timeout\"", "existing", "preserve this comment"}},
		{"kimi", ".kimi/config.toml", "# preserve this comment\n[[hooks]]\nevent = \"Stop\"\ncommand = \"existing\"\n",
			[]string{"notify kimi", "event = \"StopFailure\"", "matcher = \"AskUserQuestion\"", "existing", "preserve this comment"}},
		{"goose", ".agents/plugins/ohtty-attention/hooks/hooks.json", "", []string{"\"Stop\"", "notify goose"}},
		{"opencode", ".config/opencode/cli.json", "{\n // preserve this comment\n \"plugins\": [\"existing\",],\n}\n",
			[]string{"ohtty-attention", "existing", "preserve this comment"}},
		{"droid", ".factory/hooks.json", "{\n // preserve this comment\n \"Stop\": [{\"hooks\": [{\"type\":\"command\", \"command\":\"existing\"}]}],\n}\n",
			[]string{"\"Notification\"", "\"SessionStart\"", "notify droid", "existing", "preserve this comment"}},
		{"antigravity", ".gemini/config/hooks.json", "{\n // preserve this comment\n \"mine\": {\"Stop\": [{\"type\":\"command\", \"command\":\"existing\"}]},\n}\n",
			[]string{"\"ohtty-attention\"", "notify antigravity", "\"mine\"", "existing", "preserve this comment"}},
		{"autohand", ".autohand/config.json", "{\n // preserve this comment\n \"hooks\": {\"enabled\": false, \"hooks\": [{\"event\":\"stop\", \"command\":\"existing\"}]},\n}\n",
			[]string{"\"permission-request\"", "notify autohand", "\"enabled\": false", "existing", "preserve this comment"}},
		{"zcode", ".zcode/cli/config.json", "{\n // preserve this comment\n \"model\": \"existing\",\n}\n",
			[]string{"\"enabled\": true", "\"PermissionRequest\"", "notify zcode", "existing", "preserve this comment"}},
		{"devin", ".config/devin/config.json", "{\n // preserve this comment\n \"model\": \"existing\",\n}\n",
			[]string{"\"PermissionRequest\"", "notify devin", "existing", "preserve this comment"}},
		{"mistral-vibe", ".vibe/hooks.toml", "# preserve this comment\n[[hooks]]\nname = \"mine\"\ntype = \"notification\"\ncommand = \"existing\"\n",
			[]string{"type = \"pre_agent\"", "notify mistral-vibe", "existing", "preserve this comment"}},
		{"jcode", ".jcode/config.toml", "# preserve this comment\nmodel = \"x\"\n\n[hooks]\nturn_error = \"existing\"\n",
			[]string{"turn_end = ", "notify jcode", "existing", "preserve this comment"}},
		{"hermes", ".hermes/config.yaml", "# preserve this comment\nmodel: existing\n",
			[]string{"pre_approval_request:", "notify hermes", "existing", "preserve this comment"}},
		{"aider", ".aider.conf.yml", "# preserve this comment\nmodel: existing\n",
			[]string{"notifications: true", "notify aider", "</dev/null", "existing", "preserve this comment"}},
		{"kiro", ".kiro/hooks/ohtty-attention.json", "", []string{"\"trigger\": \"PermissionRequest\"", "notify kiro"}},
		{"grok", ".grok/hooks/ohtty-attention.json", "", []string{"\"StopFailure\"", "notify grok"}},
		{"pi", ".pi/agent/extensions/ohtty-attention.ts", "", []string{"agent_settled", "\"pi\""}},
		{"kilo", ".config/kilo/plugin/ohtty-attention.js", "", []string{"session.idle", "\"kilo\""}},
		{"crush", ".config/crush/crushrc", "# preserve this comment\nhook add TurnEnd --name mine --command existing\nmodel large x\n",
			[]string{"hook add PermissionRequest --name ohtty-attention", "notify crush' # ohtty-attention", "existing", "preserve this comment"}},
		{"amp", ".config/amp/plugins/ohtty-attention.ts", "", []string{"agent.end", "\"amp\""}},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			for _, key := range []string{"QWEN_HOME", "COPILOT_HOME", "KIMI_SHARE_DIR", "XDG_CONFIG_HOME", "GEMINI_CLI_HOME",
				"VIBE_HOME", "HERMES_HOME", "CRUSH_GLOBAL_CONFIG", "AUTOHAND_HOME", "CLINE_DIR", "PI_CODING_AGENT_DIR"} {
				t.Setenv(key, "")
			}
			home := t.TempDir()
			c := Config{Home: home, Root: t.TempDir(), Executable: filepath.Join(home, "Ohtty's App", "ohtty")}
			path := filepath.Join(home, filepath.FromSlash(tc.file))
			if tc.original != "" {
				if err := write(path, []byte(tc.original), 0600); err != nil {
					t.Fatal(err)
				}
			}
			apply := func(undo bool) {
				t.Helper()
				changes, err := c.PreviewAgent(tc.agent, undo)
				if err != nil || len(changes) == 0 {
					t.Fatalf("preview returned %d changes, %v", len(changes), err)
				}
				if err := c.Apply(changes); err != nil {
					t.Fatal(err)
				}
				if changes, err := c.PreviewAgent(tc.agent, undo); err != nil || len(changes) != 0 {
					t.Fatalf("second preview returned %d changes, %v", len(changes), err)
				}
			}
			apply(false)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, expected := range tc.installed {
				if !bytes.Contains(data, []byte(expected)) {
					t.Errorf("expected %q in %s", expected, data)
				}
			}
			apply(true)
			data, err = os.ReadFile(path)
			if tc.original == "" {
				if !os.IsNotExist(err) {
					t.Fatalf("managed file still exists: %v", err)
				}
			} else if err != nil || !bytes.Contains(data, []byte("existing")) || !bytes.Contains(data, []byte("preserve this comment")) ||
				bytes.Contains(data, []byte("ohtty-attention")) || bytes.Contains(data, []byte(" notify ")) {
				t.Fatalf("existing settings were changed: %s, %v", data, err)
			}
		})
	}
}

func TestKimiUpgradeReplacesTheStopOnlyBlock(t *testing.T) {
	t.Setenv("KIMI_SHARE_DIR", "")
	home := t.TempDir()
	c := Config{Home: home, Root: t.TempDir(), Executable: filepath.Join(home, "ohtty")}
	path := filepath.Join(home, ".kimi", "config.toml")
	legacy := fmt.Appendf(nil, "# keep\n\n# ohtty-attention\n[[hooks]]\nevent = \"Stop\"\ncommand = %s\ntimeout = 2\n", jsonString(c.notifyCommand("kimi")))
	if err := write(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	if status := c.AgentStatus("kimi"); status.State != HookNeedsUpdate {
		t.Fatalf("legacy install status %+v", status)
	}
	changes, err := c.PreviewAgent("kimi", false)
	if err != nil || len(changes) != 1 {
		t.Fatalf("preview %v %v", changes, err)
	}
	if err := c.Apply(changes); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if bytes.Count(data, []byte("# ohtty-attention")) != 1 || bytes.Count(data, []byte("event = \"Stop\"")) != 1 {
		t.Fatalf("upgraded config %s", data)
	}
	changes, err = c.PreviewAgent("kimi", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(changes); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "# keep\n" {
		t.Fatalf("removed config %q", data)
	}
}

func TestEarlierReleaseHooksNeedUpdate(t *testing.T) {
	for _, key := range []string{"COPILOT_HOME", "KIMI_SHARE_DIR"} {
		t.Setenv(key, "")
	}
	home := t.TempDir()
	c := Config{Home: home, Root: t.TempDir(), Executable: filepath.Join(home, testExecutableName())}
	if err := write(c.Executable, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	entry := map[string]any{"type": "command", "exec": c.Executable, "args": []string{"notify", "copilot"}, "timeoutSec": 2}
	earlier := map[string][]byte{
		"copilot": hookJSON(map[string]any{"version": 1, "hooks": map[string]any{"Stop": []any{entry}, "Notification": []any{entry}}}),
		"kimi":    fmt.Appendf(nil, "\n# ohtty-attention\n[[hooks]]\nevent = \"Stop\"\ncommand = %s\ntimeout = 2\n", jsonString(c.notifyCommand("kimi"))),
	}
	// Releases before beforeSubmitPrompt installed only stop and sessionStart.
	cursorEarlier, err := editCursorHooks(nil, c.notifyCommand("cursor"), false, true)
	if err != nil || bytes.Contains(cursorEarlier, []byte("beforeSubmitPrompt")) {
		t.Fatalf("earlier cursor hooks %s %v", cursorEarlier, err)
	}
	earlier["cursor"] = cursorEarlier
	files := map[string]string{"copilot": ".copilot/hooks/ohtty-attention.json", "kimi": ".kimi/config.toml", "cursor": ".cursor/hooks.json"}
	for agent, content := range earlier {
		path := filepath.Join(home, filepath.FromSlash(files[agent]))
		if err := write(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		// The receipt of the earlier install must not turn an update into "rewritten".
		if err := write(c.agentReceipt(agent), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if status := c.AgentStatus(agent); status.State != HookNeedsUpdate {
			t.Fatalf("%s: status %+v", agent, status)
		}
		changes, err := c.PreviewAgentChange(agent, false)
		if err != nil || len(changes) == 0 {
			t.Fatalf("%s: preview %v %v", agent, changes, err)
		}
		if err := c.ApplyAgentChange(agent, changes, false); err != nil {
			t.Fatal(err)
		}
		if status := c.AgentStatus(agent); status.State != HookInstalled {
			t.Fatalf("%s: after update %+v", agent, status)
		}
	}
}

// OpenCode 2.1 ends turns with session.execution.* and no longer sends
// session.idle; a plugin installed by an earlier release is upgraded.
func TestOpenCodePluginFollowsExecutionEvents(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, earlier := range [][]byte{openCodeAttentionV2, openCodeAttentionV1} {
		home := t.TempDir()
		c := Config{Home: home, Root: t.TempDir(), Executable: filepath.Join(home, "ohtty")}
		path := filepath.Join(home, ".config", "opencode", "ohtty-attention", "tui.js")
		if err := write(path, template(earlier, c.Executable, "opencode"), 0600); err != nil {
			t.Fatal(err)
		}
		if state := c.AgentStatus("opencode").State; state == HookRewritten || state == HookCheckFailed {
			t.Fatalf("an earlier ohtty plugin was treated as foreign: %s", state)
		}
		changes, err := c.PreviewAgent("opencode", false)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(changes); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range []string{"session.execution.succeeded", "session.execution.interrupted",
			"session.execution.failed", "session.execution.started", "session.idle", "permission.asked"} {
			if !bytes.Contains(data, []byte(`"`+event+`"`)) {
				t.Errorf("upgraded plugin does not listen for %s", event)
			}
		}
	}
}

// TestCursorEarlierInstallBesideOtherToolsNeedsUpdate covers a hooks.json
// where another tool appended entries after ohtty's earlier install.
func TestCursorEarlierInstallBesideOtherToolsNeedsUpdate(t *testing.T) {
	home := t.TempDir()
	c := Config{Home: home, Root: t.TempDir(), Executable: filepath.Join(home, testExecutableName())}
	if err := write(c.Executable, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ours := map[string]any{"command": c.notifyCommand("cursor"), "timeout": 5}
	other := map[string]any{"command": "other-tool"}
	path := filepath.Join(home, ".cursor", "hooks.json")
	content := hookJSON(map[string]any{"version": 1, "hooks": map[string]any{
		"beforeSubmitPrompt": []any{other}, "stop": []any{ours, other}, "sessionStart": []any{ours},
	}})
	if err := write(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	if err := write(c.agentReceipt("cursor"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if status := c.AgentStatus("cursor"); status.State != HookNeedsUpdate {
		t.Fatalf("status %+v", status)
	}
	changes, err := c.PreviewAgentChange("cursor", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ApplyAgentChange("cursor", changes, false); err != nil {
		t.Fatal(err)
	}
	if status := c.AgentStatus("cursor"); status.State != HookInstalled {
		t.Fatalf("after update %+v", status)
	}
	data, _ := os.ReadFile(path)
	if bytes.Count(data, []byte("other-tool")) != 2 || bytes.Count(data, []byte(" notify cursor")) != 3 {
		t.Fatalf("updated %s", data)
	}
}
