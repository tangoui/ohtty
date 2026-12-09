package codex

import (
	"regexp"

	"golang.org/x/sys/windows"
)

// bareWord matches a path that cmd and PowerShell both read as one command
// word, without quotes: they quote and call a program differently.
var bareWord = regexp.MustCompile(`^[A-Za-z]:\\[A-Za-z0-9_.~\\-]+$`)

// terminalHookCommand returns the hook command that reports a Codex event
// to ohtty at executable, or "" when the path cannot be written in it.
// Codex runs a hook command in the session's shell, PowerShell or cmd, so
// the command uses neither's quoting nor its way to set a variable: the
// executable is a bare path, its short form if needed, and notify-launch
// stands for OHTTY_HOOK_SOURCE=launch.
func terminalHookCommand(executable string) string {
	path := executable
	if !bareWord.MatchString(path) {
		path = shortPath(path)
	}
	if !bareWord.MatchString(path) {
		return ""
	}
	return path + " notify-launch codex"
}

func shortPath(path string) string {
	long, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(long, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}
