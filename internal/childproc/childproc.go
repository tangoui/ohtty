// Package childproc prepares child processes that run in the background.
package childproc

import (
	"context"
	"os/exec"
)

// Background keeps cmd from opening a console window. ohtty runs without a
// console on Windows, so each console program it starts would otherwise
// get a window of its own. GUI programs are unaffected.
func Background(cmd *exec.Cmd) *exec.Cmd {
	background(cmd)
	return cmd
}

// CommandContext is exec.CommandContext for a background program run with
// the environment env (nil for this process's), started as Launcher says.
func CommandContext(ctx context.Context, env []string, path string, args ...string) *exec.Cmd {
	path, args = Launcher(path, args, env)
	cmd := Background(exec.CommandContext(ctx, path, args...))
	cmd.Env = env
	return cmd
}
