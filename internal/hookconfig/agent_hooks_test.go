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
	} {
		t.Run(tc.agent, func(t *testing.T) {
			for _, key := range []string{"QWEN_HOME", "COPILOT_HOME", "KIMI_SHARE_DIR", "XDG_CONFIG_HOME", "GEMINI_CLI_HOME"} {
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
