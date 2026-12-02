// Package childproc prepares child processes that run in the background.
package childproc

import "os/exec"

// Background keeps cmd from opening a console window. ohtty runs without a
// console on Windows, so each console program it starts would otherwise
// get a window of its own. GUI programs are unaffected.
func Background(cmd *exec.Cmd) *exec.Cmd {
	background(cmd)
	return cmd
}
