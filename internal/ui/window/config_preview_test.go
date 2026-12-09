package window

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/hookconfig"
	"github.com/tangoui/ohtty/internal/core/i18n"
)

func TestHookPreviewSummary(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lang  i18n.Language
		id    agent.ID
		undo  bool
		paths []string
		want  string
	}{
		{"Kimi install", i18n.English, "kimi", false, []string{"~/.kimi/config.toml"}, "Add one Stop hook to ~/.kimi/config.toml for completion notifications."},
		{"Kimi removal", i18n.Chinese, "kimi", true, []string{"~/.kimi/config.toml"}, "移除 ohtty 在 ~/.kimi/config.toml 添加的 1 个 Stop 钩子，保留其他配置。"},
		{"Goose multi-file", i18n.English, "goose", false, []string{"plugin.json", "hooks.json"}, "Set up Goose notifications across 2 configuration files."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hookPreviewSummary(tc.lang, tc.id, tc.undo, tc.paths); got != tc.want {
				t.Fatalf("summary = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPreviewPathShortensOnlyHome(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "user")
	for _, tc := range []struct {
		path, home, want string
	}{
		{filepath.Join(home, ".kimi", "config.toml"), home, "~/.kimi/config.toml"},
		{home, home, "~"},
		{filepath.Join(root, "user-backup", "config"), home, filepath.Join(root, "user-backup", "config")},
		{filepath.Join(home, "config"), "", filepath.Join(home, "config")},
		{"relative.toml", home, "relative.toml"},
	} {
		if got := shortenPreviewPath(tc.path, tc.home); got != tc.want {
			t.Errorf("shortenPreviewPath(%q, %q) = %q, want %q", tc.path, tc.home, got, tc.want)
		}
	}
}

func TestPreviewDistinguishesNewFileFromExistingEmptyFile(t *testing.T) {
	dir := t.TempDir()
	config := hookconfig.Config{Home: dir, Root: dir, Executable: filepath.Join(dir, "ohtty"), Isolated: true}
	path := filepath.Join(dir, ".kimi", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, exists := range []bool{false, true} {
		if exists {
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		changes, err := config.PreviewAgentChange("kimi", false)
		if err != nil || len(changes) != 1 {
			t.Fatalf("Kimi preview = %v, %v", changes, err)
		}
		if changes[0].CreatesFile() == exists {
			t.Fatalf("CreatesFile() = %v with existing file = %v", changes[0].CreatesFile(), exists)
		}
	}
}
