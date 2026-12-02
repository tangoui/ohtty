package agenthook

import (
	"os"
	"path/filepath"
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
