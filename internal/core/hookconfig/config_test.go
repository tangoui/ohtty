package hookconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInstallPreservesHookIndexesAndNotify(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "ohtty")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(home, ".claude", "settings.json")
	codexPath := filepath.Join(home, ".codex", "hooks.json")
	configPath := filepath.Join(home, ".codex", "config.toml")
	exec := filepath.Join(home, "Applications", "My App", "ohtty")
	claude := `{"env":{"keep":true},"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"pre"}]}],"Notification":[{"hooks":[{"type":"command","command":"existing notify"}]}],"Stop":[{"hooks":[{"type":"command","command":"existing stop"}]}],"UserPromptSubmit":[],"SessionStart":[],"SessionEnd":[],"SubagentStart":[],"SubagentStop":[],"PostToolUse":[],"PreCompact":[],"PostCompact":[],"PermissionRequest":[]}}`
	codex := `{"hooks":{"pre_tool_use":[{"hooks":[{"type":"command","command":"pre"}]}],"permission_request":[{"hooks":[{"type":"command","command":"existing approval A"}]},{"hooks":[{"type":"command","command":"existing approval B"}]}],"session_start":[],"user_prompt_submit":[],"stop":[]}}`
	trust := `[hooks.state."/tmp/hooks.json:permission_request:1:0"]
trusted_hash="old"
`
	toml := "# user comment\nnotify = [\n  \"/path to/bin\", 'existing arg',\n]\nfeatures.hooks = true\n\n" + trust
	files := map[string]string{claudePath: claude, codexPath: codex, configPath: toml}
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	config := Config{Home: home, Root: root, Executable: exec}
	plan, err := config.Preview(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 3 {
		t.Fatalf("expected three changed files, got %d", len(plan))
	}
	if err := config.Apply(plan); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(configPath)
	if !strings.Contains(string(b), trust) || !strings.Contains(string(b), `"notify-chain", "/path to/bin", "existing arg"`) {
		t.Fatalf("Codex config: %s", b)
	}
	b, _ = os.ReadFile(codexPath)
	if got := hookCommands(t, b, "permission_request"); len(got) != 3 || !slices.Equal(got[:2], []string{"existing approval A", "existing approval B"}) || !strings.HasSuffix(got[2], " notify codex") {
		t.Fatalf("Codex hooks %s", b)
	}
	// Codex 0.17x TUI sessions do not always run the legacy notify program, so
	// completion, identity and prompt tracking also come from global hooks.
	for _, event := range []string{"stop", "session_start", "user_prompt_submit"} {
		if got := hookCommands(t, b, event); len(got) != 1 || !strings.HasSuffix(got[0], " notify codex") {
			t.Fatalf("Codex %s hooks %v in %s", event, got, b)
		}
	}
	b, _ = os.ReadFile(claudePath)
	if notification, stop := hookCommands(t, b, "Notification"), hookCommands(t, b, "Stop"); len(notification) != 2 || len(stop) != 2 || notification[0] != "existing notify" || stop[0] != "existing stop" {
		t.Fatalf("Claude hooks %s", b)
	}
	plan, err = config.Preview(false)
	if err != nil || len(plan) != 0 {
		t.Fatalf("non-idempotent preview: %v %v", plan, err)
	}
	b, _ = os.ReadFile(configPath)
	b = append(b, []byte("# edited after installation\n")...)
	if err := os.WriteFile(configPath, b, 0600); err != nil {
		t.Fatal(err)
	}
	plan, err = config.Preview(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Apply(plan); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(configPath)
	if !strings.Contains(string(b), trust) || !strings.Contains(string(b), "# edited after installation") || strings.Contains(string(b), "notify-chain") {
		t.Fatalf("reverted config %s", b)
	}
	b, _ = os.ReadFile(codexPath)
	if !strings.Contains(string(b), "existing approval B") || strings.Contains(string(b), "notify codex") {
		t.Fatalf("reverted Codex hooks %s", b)
	}
	b, _ = os.ReadFile(claudePath)
	if !strings.Contains(string(b), "existing notify") || strings.Contains(string(b), "notify claude") {
		t.Fatalf("reverted Claude hooks %s", b)
	}
}

func hookCommands(t *testing.T, data []byte, event string) []string {
	t.Helper()
	var config struct {
		Hooks map[string][]struct{ Hooks []struct{ Command string } }
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	var commands []string
	for _, group := range config.Hooks[event] {
		for _, hook := range group.Hooks {
			commands = append(commands, hook.Command)
		}
	}
	return commands
}

func TestApplyRejectsStalePreview(t *testing.T) {
	home := t.TempDir()
	c := Config{Home: home, Root: home, Executable: "/App/ohtty"}
	changes, err := c.Preview(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("# added\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if c.Apply(changes) == nil {
		t.Fatal("stale preview applied")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); !os.IsNotExist(err) {
		t.Fatalf("partial install: %v", err)
	}
}

func TestClaudeQuestionHooksAddMatchedGroupsAndUndo(t *testing.T) {
	original := []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"existing"}]}]}}`)
	events := []string{"PreToolUse", "PostToolUse", "PermissionRequest"}
	added, err := editJSON(original, events, "ohtty notify claude", false, false)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Hooks map[string][]struct{ Matcher string }
	}
	if err := json.Unmarshal(added, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Hooks["PreToolUse"]) != 2 || result.Hooks["PreToolUse"][1].Matcher != "AskUserQuestion" ||
		len(result.Hooks["PostToolUse"]) != 1 || result.Hooks["PostToolUse"][0].Matcher != "AskUserQuestion" ||
		len(result.Hooks["PermissionRequest"]) != 1 || result.Hooks["PermissionRequest"][0].Matcher != "" {
		t.Fatalf("unexpected hook groups: %+v", result.Hooks)
	}
	removed, err := editJSON(added, events, "ohtty notify claude", true, false)
	if err != nil || strings.Contains(string(removed), "ohtty notify") || !strings.Contains(string(removed), "existing") {
		t.Fatalf("unexpected undo: %s, %v", removed, err)
	}
}
