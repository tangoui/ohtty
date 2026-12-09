package daemon

import (
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/childproc"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/sys/pty"
)

// startPTY starts a terminal process, after launchable turns o into a
// command this platform can start directly.
func startPTY(o pty.Options) (*pty.PTY, error) { return pty.Start(launchable(o)) }

// launchable makes o a command Windows can start, as childproc.Launcher
// describes.
func launchable(o pty.Options) pty.Options {
	var rest []string
	if len(o.Args) > 1 {
		rest = o.Args[1:]
	}
	path, args := childproc.Launcher(o.Path, rest, o.Env)
	if path != o.Path {
		o.Path, o.Args = path, append([]string{path}, args...)
	}
	return o
}

// launchProblem reports a launcher that cannot start because the program it
// runs is gone, as after an interrupted update of an npm package, before a
// terminal shows cmd.exe's message about it.
func launchProblem(o pty.Options) error {
	if missing := childproc.MissingProgram(o.Path, o.Env); missing != "" {
		program := strings.TrimSuffix(filepath.Base(o.Path), filepath.Ext(o.Path))
		return i18n.NewError("backend.launcherTargetMissing", "program", program, "path", missing)
	}
	return nil
}
