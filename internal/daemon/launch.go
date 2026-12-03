package daemon

import "github.com/tangoui/tango/sys/pty"

// startPTY starts a terminal process, after launchable turns o into a
// command this platform can start directly (launch_windows.go).
func startPTY(o pty.Options) (*pty.PTY, error) { return pty.Start(launchable(o)) }
