// Package envscrub removes the caller's agent and terminal session markers.
package envscrub

import (
	"os"
	"strings"
)

func inheritedMarker(key string) bool {
	key = strings.ToUpper(key)
	switch key {
	case "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY":
		return false
	case "CLAUDECODE", "CLAUDE_PID", "CODEX_THREAD_ID", "CODEX_SESSION_ID", "CODEX_TOOL_CALL_ID",
		"CODEX_CI", "CODEX_VERSION", "__CFBUNDLEIDENTIFIER", "TERM_SESSION_ID":
		return true
	}
	// These describe the launcher, including its nested-session and IPC
	// state. Provider configuration such as CODEX_HOME and CLAUDE_CONFIG_DIR
	// stays available, along with PATH, HOME, proxies and the SSH agent.
	for _, prefix := range [...]string{"CLAUDE_CODE_", "CLAUDE_AGENT_SDK_", "ORCA_", "CODEX_SANDBOX", "CODEX_MANAGED_",
		"TERM_PROGRAM", "ITERM_", "GHOSTTY_", "OTTY_", "MINCODE_"} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// Filter copies a supplied environment. Call it before applying child-specific
// overrides. Keeping an empty slice non-nil prevents implicit inheritance.
func Filter(env []string) []string {
	clean := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if !inheritedMarker(key) {
			clean = append(clean, entry)
		}
	}
	return clean
}

func Environ() []string { return Filter(os.Environ()) }

// ScrubProcess runs before dispatching any binary role. The app's own hook
// routing variables are intentionally carried by the notify subcommands.
func ScrubProcess() error {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if inheritedMarker(key) {
			if err := os.Unsetenv(key); err != nil {
				return err
			}
		}
	}
	return nil
}
