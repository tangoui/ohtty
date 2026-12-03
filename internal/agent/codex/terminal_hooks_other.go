//go:build !windows

package codex

import "strings"

// terminalHookCommand returns the hook command that reports a Codex event
// to ohtty at executable. Codex runs it with sh -lc.
func terminalHookCommand(executable string) string {
	return "OHTTY_HOOK_SOURCE=launch '" + strings.ReplaceAll(executable, "'", "'\\''") + "' notify codex"
}
