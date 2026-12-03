package codex

import (
	"runtime"
	"testing"
)

func TestTerminalHookTrustMatchesOnlySessionDeclaration(t *testing.T) {
	executable := "/tmp/ohtty"
	if runtime.GOOS == "windows" {
		executable = `C:\Tools\ohtty.exe`
	}
	want := terminalHookCommands(executable)
	actual := make([]TerminalHook, 0, len(want))
	for _, hook := range want {
		hook.Hash = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		actual = append(actual, hook)
	}
	spoof := actual[0]
	spoof.Source = "user"
	spoof.Key = "/home/user/.codex/hooks.json:session_start:0:0"
	found, err := matchTerminalHooks(want, append(actual, spoof))
	if err != nil || len(found) != len(want) {
		t.Fatalf("matched %v, %v", found, err)
	}
	actual[0].Command += " altered"
	if _, err := matchTerminalHooks(want, actual); err == nil {
		t.Fatal("modified command passed trust validation")
	}
}
