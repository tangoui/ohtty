package hookconfig

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func testExecutableName() string {
	if runtime.GOOS == "windows" {
		return "ohtty.exe"
	}
	return "ohtty"
}

func TestAgentHookStatusAndPreview(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "qwen-code", "opencode", "opencode2", "kimi", "copilot", "goose", "gemini", "cursor",
		"openclaude", "codebuddy", "qoder", "qoder-cn", "command-code", "aug", "devin", "droid", "grok", "kiro", "antigravity",
		"autohand", "hermes", "aider", "mistral-vibe", "jcode", "cline", "pi", "omp", "mimo-code", "kilo", "zcode"} {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			program := testExecutableName()
			old := Config{Home: home, Root: t.TempDir(), Executable: filepath.Join(home, "Old App's", program), Isolated: true}
			current := old
			current.Executable = filepath.Join(home, "New App", program)
			for _, executable := range []string{old.Executable, current.Executable} {
				if err := write(executable, []byte("#!/bin/sh\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			status := func(config Config, want AgentHookState) {
				t.Helper()
				if got := config.AgentStatus(agent); got.State != want {
					t.Fatalf("status = %+v, want %s", got, want)
				}
			}
			change := func(c Config, undo bool) []Change {
				t.Helper()
				changes, err := c.PreviewAgentChange(agent, undo)
				if err != nil || len(changes) == 0 || changes[0].Diff(2) == "" {
					t.Fatalf("preview = %d changes, %v", len(changes), err)
				}
				if err := c.ApplyAgentChange(agent, changes, undo); err != nil {
					t.Fatal(err)
				}
				return changes
			}
			status(old, HookNotInstalled)
			change(old, false)
			status(old, HookInstalled)
			status(current, HookNeedsUpdate)
			if err := os.Remove(old.Executable); err != nil {
				t.Fatal(err)
			}
			status(current, HookMissingTarget)
			updated := change(current, false)
			status(current, HookInstalled)
			if err := os.Remove(updated[0].Path); err != nil {
				t.Fatal(err)
			}
			status(current, HookRewritten)
			change(current, false)
			change(current, true)
			status(current, HookNotInstalled)
		})
	}
}

func TestAgentHookApplyRejectsConcurrentEdit(t *testing.T) {
	home := t.TempDir()
	config := Config{Home: home, Root: t.TempDir(), Executable: "/tmp/ohtty", Isolated: true}
	changes, err := config.PreviewAgentChange("qwen-code", false)
	if err != nil || len(changes) != 1 {
		t.Fatalf("preview = %v, %v", changes, err)
	}
	expected := []byte("{\"theme\": \"dark\"}\n")
	if err := write(changes[0].Path, expected, 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.ApplyAgentChange("qwen-code", changes, false); err == nil {
		t.Fatal("applied stale preview")
	}
	if data, err := os.ReadFile(changes[0].Path); err != nil || string(data) != string(expected) {
		t.Fatalf("concurrent edit = %s, %v", data, err)
	}
}
