package hookconfig

import (
	"bytes"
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
			[]string{"\"PermissionRequest\"", "notify qwen-code", "existing", "preserve this comment"}},
		{"copilot", ".copilot/hooks/ohtty-attention.json", "", []string{"\"Stop\"", "\"Notification\"", "\"exec\"", "\"copilot\""}},
		{"kimi", ".kimi/config.toml", "# preserve this comment\n[[hooks]]\nevent = \"Stop\"\ncommand = \"existing\"\n",
			[]string{"notify kimi", "existing", "preserve this comment"}},
		{"goose", ".agents/plugins/ohtty-attention/hooks/hooks.json", "", []string{"\"Stop\"", "notify goose"}},
		{"opencode", ".config/opencode/cli.json", "{\n // preserve this comment\n \"plugins\": [\"existing\",],\n}\n",
			[]string{"ohtty-attention", "existing", "preserve this comment"}},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			for _, key := range []string{"QWEN_HOME", "COPILOT_HOME", "KIMI_SHARE_DIR", "XDG_CONFIG_HOME"} {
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
