package envscrub

import (
	"slices"
	"testing"
)

func TestFilterDropsParentSessionAndKeepsUserEnvironment(t *testing.T) {
	keep := []string{"PATH=/usr/bin", "HOME=/tmp/profile", "LANG=en_US.UTF-8", "HTTPS_PROXY=http://localhost:8080", "SSH_AUTH_SOCK=/tmp/agent.sock", "CODEX_HOME=/tmp/codex", "CLAUDE_CONFIG_DIR=/tmp/claude", "OHTTY_IPC_ENDPOINT=/tmp/profile", "OHTTY_PANE_INSTANCE=test", "TERM=xterm-256color", "OTHER=has=equals", "CLAUDE_CODE_OAUTH_TOKEN=fixture", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDE_CODE_USE_VERTEX=1", "CLAUDE_CODE_USE_FOUNDRY=1", "OPENAI_API_KEY=fixture", "CUSTOM_PROVIDER_KEY=fixture"}
	drop := []string{"CLAUDECODE=1", "CLAUDE_CODE_CHILD_SESSION=1", "CLAUDE_CODE_MESSAGING_TOKEN=test", "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1", "CLAUDE_PID=12", "CLAUDE_AGENT_SDK_VERSION=test", "ORCA_SESSION_ID=test", "CODEX_THREAD_ID=test", "CODEX_SESSION_ID=test", "CODEX_TOOL_CALL_ID=test", "CODEX_SANDBOX_NETWORK_DISABLED=1", "CODEX_CI=1", "CODEX_MANAGED_TEST=1", "__CFBundleIdentifier=test", "TERM_PROGRAM=Apple_Terminal", "TERM_PROGRAM_VERSION=test", "TERM_SESSION_ID=test", "ITERM_SESSION_ID=test", "GHOSTTY_RESOURCES_DIR=test", "OTTY_PANE_ID=test", "MINCODE_PROJECT=test"}
	input := append(slices.Clone(drop), keep...)
	if got := Filter(input); !slices.Equal(got, keep) {
		t.Fatalf("filtered environment = %q", got)
	}
	if !slices.Equal(input[:len(drop)], drop) {
		t.Fatal("filter mutated the input environment")
	}
}

func TestScrubProcessClearsOnlyParentMarkers(t *testing.T) {
	t.Setenv("CLAUDE_CODE_CHILD_SESSION", "fixture")
	t.Setenv("CODEX_THREAD_ID", "fixture")
	t.Setenv("CODEX_HOME", "/tmp/config")
	if err := ScrubProcess(); err != nil {
		t.Fatal(err)
	}
	got := Environ()
	if !slices.Contains(got, "CODEX_HOME=/tmp/config") || slices.Contains(got, "CLAUDE_CODE_CHILD_SESSION=fixture") || slices.Contains(got, "CODEX_THREAD_ID=fixture") {
		t.Fatal("process filter removed configuration or retained a session marker")
	}
}
