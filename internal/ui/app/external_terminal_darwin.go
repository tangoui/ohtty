package app

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
)

func openExternalTerminal(host model.TerminalHost) error {
	host = host.Validated()
	bundle := terminalBundleID(host)
	if bundle == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	switch bundle {
	case model.OrcaBundleID:
		if strings.HasPrefix(host.OrcaTerminal, "term_") || strings.HasPrefix(host.OrcaTerminal, "o_term_") {
			for _, cli := range []string{"/usr/local/bin/orca", "/opt/homebrew/bin/orca", "/Applications/Orca.app/Contents/Resources/bin/orca"} {
				if info, err := os.Stat(cli); err != nil || !info.Mode().IsRegular() {
					continue
				}
				cmd := exec.CommandContext(ctx, cli, "terminal", "switch", "--environment", "local", "--terminal", host.OrcaTerminal)
				if cmd.Run() == nil {
					break
				}
			}
		}
	case "com.apple.Terminal":
		if host.TTY != "" && selectExternalTerminal(ctx, terminalScript, host.TTY) {
			return nil
		}
	case "com.googlecode.iterm2":
		if (host.ITermSessionID != "" || host.TTY != "") &&
			selectExternalTerminal(ctx, itermScript, host.ITermSessionID, host.TTY) {
			return nil
		}
	}
	fallback, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(fallback, "/usr/bin/open", "-b", bundle).Run()
}

func selectExternalTerminal(ctx context.Context, script string, args ...string) bool {
	// Positional parameters keep terminal identifiers out of AppleScript source.
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", append([]string{"-"}, args...)...)
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

const terminalScript = `
on run argv
	set targetTTY to item 1 of argv
	if not (application id "com.apple.Terminal" is running) then return false
	tell application id "com.apple.Terminal"
		repeat with w in windows
			repeat with t in tabs of w
				if tty of t is targetTTY then
					set selected tab of w to t
					set miniaturized of w to false
					set index of w to 1
					activate
					return true
				end if
			end repeat
		end repeat
	end tell
	return false
end run
`

const itermScript = `
on run argv
	set sessionID to item 1 of argv
	set targetTTY to item 2 of argv
	if not (application id "com.googlecode.iterm2" is running) then return false
	tell application id "com.googlecode.iterm2"
		repeat with w in windows
			repeat with t in tabs of w
				repeat with s in sessions of t
					set matchesID to false
					if sessionID is not "" then
						set uid to unique ID of s
						set matchesID to (uid is sessionID or sessionID ends with (":" & uid))
					end if
					if matchesID or (sessionID is "" and targetTTY is not "" and tty of s is targetTTY) then
						set miniaturized of w to false
						set index of w to 1
						select t
						select s
						activate
						return true
					end if
				end repeat
			end repeat
		end repeat
	end tell
	return false
end run
`
