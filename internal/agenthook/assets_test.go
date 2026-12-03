package agenthook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestClaudePluginExtractsCompleteVersion(t *testing.T) {
	root := t.TempDir()
	plugin, err := ClaudePlugin(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".claude-plugin/plugin.json", "hooks/hooks.json", "bin/report.sh"} {
		if _, err := os.Stat(filepath.Join(plugin, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	if again, err := ClaudePlugin(root); err != nil || again != plugin {
		t.Fatalf("second lookup = %q, %v, want %q", again, err, plugin)
	}
}

// Claude Code runs a shell-form hook with Git Bash on Windows and, when it
// finds none, with PowerShell, where report.sh does not run. The Windows
// plugin runs ohtty from PowerShell itself for every event.
func TestClaudePluginHooksRunOnWindows(t *testing.T) {
	plugin, err := ClaudePlugin(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	type hook struct{ Type, Shell, Command string }
	read := func(data []byte) map[string][]hook {
		var config struct {
			Hooks map[string][]struct{ Hooks []hook }
		}
		if err := json.Unmarshal(data, &config); err != nil {
			t.Fatal(err)
		}
		events := map[string][]hook{}
		for event, groups := range config.Hooks {
			for _, group := range groups {
				events[event] = append(events[event], group.Hooks...)
			}
		}
		return events
	}
	source, err := embeddedPlugins.ReadFile(claudeAssets + "/hooks/hooks.json")
	if err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(filepath.Join(plugin, "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	want, got := read(source), read(written)
	if len(got) != len(want) || len(got) == 0 {
		t.Fatalf("events %v, want %v", got, want)
	}
	for event, hooks := range got {
		if len(hooks) != len(want[event]) {
			t.Fatalf("%s: %d hooks, want %d", event, len(hooks), len(want[event]))
		}
		for _, h := range hooks {
			if runtime.GOOS != "windows" {
				if h.Shell != "" || !strings.Contains(h.Command, "report.sh") {
					t.Errorf("%s: %+v", event, h)
				}
				continue
			}
			if h.Shell != "powershell" || !strings.Contains(h.Command, "$env:OHTTY_HOOK_SOURCE='launch'") ||
				!strings.Contains(h.Command, "& $env:OHTTY_HOOK_EXECUTABLE notify claude") || strings.Contains(h.Command, "report.sh") {
				t.Errorf("%s: %+v", event, h)
			}
		}
	}
}
