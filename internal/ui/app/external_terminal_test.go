package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestExternalNotificationKeepsOnlyTerminalIdentifiers(t *testing.T) {
	env := map[string]string{
		"__CFBundleIdentifier": "com.stablyai.orca", "TERM_PROGRAM": "Orca", "TERM_SESSION_ID": "terminal-A",
		"ITERM_SESSION_ID": "w0t0p0:abc", "ORCA_TERMINAL_HANDLE": "term_123",
		"ORCA_SESSION_ID": "session-123", "ORCA_PAIRING_CODE": "pairing-secret", "CLAUDE_CODE_MESSAGING_TOKEN": "agent-secret",
	}
	project := t.TempDir()
	host := captureTerminalHost(func(key string) (string, bool) { v, ok := env[key]; return v, ok }, "/dev/ttys004", project)
	if host.BundleID != "com.stablyai.orca" || host.Program != "Orca" || host.SessionID != "terminal-A" ||
		host.ITermSessionID != "w0t0p0:abc" || host.OrcaTerminal != "term_123" || host.OrcaSession != "session-123" ||
		host.TTY != "/dev/ttys004" || host.CWD != project {
		t.Fatalf("missing terminal identifiers: %+v", host)
	}
	b, err := json.Marshal(targetForEvent(model.AttentionEvent{TerminalHost: host}))
	if err != nil || strings.Contains(string(b), "secret") {
		t.Fatalf("unexpected payload %s, %v", b, err)
	}
	var got notificationTarget
	if err := json.Unmarshal(b, &got); err != nil || got.TerminalHost != host {
		t.Fatalf("terminal destination did not survive notification data: %+v, %v", got, err)
	}
}

func TestTerminalHostFallbackBundle(t *testing.T) {
	for _, tc := range []struct{ program, handle, bundle string }{
		{"Apple_Terminal", "", "com.apple.Terminal"},
		{"iTerm.app", "", "com.googlecode.iterm2"},
		{"", "term_abc", "com.stablyai.orca"},
		{"unrecognized", "", ""},
	} {
		host := model.TerminalHost{Program: tc.program, OrcaTerminal: tc.handle}
		if got := terminalBundleID(host); got != tc.bundle {
			t.Errorf("bundle for %+v = %q, want %q", host, got, tc.bundle)
		}
	}
}
