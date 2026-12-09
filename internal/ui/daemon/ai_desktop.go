package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

type desktopRole uint8

const (
	desktopUnknown desktopRole = iota
	desktopWindow
	desktopNotify
	desktopMigration
	desktopDaemon
	desktopHostNotify
)

func (d *Daemon) peerDesktopRole(identity ipc.PeerProcess) desktopRole {
	process, found := identity.Current()
	if found && process.PID == os.Getpid() {
		return desktopDaemon
	}
	executable, err := os.Executable()
	if !found || err != nil || !filepath.IsAbs(process.Executable) {
		return desktopUnknown
	}
	if process.FirstArg == "pty-host" {
		return desktopHostNotify
	}
	if role := verifyDesktopRole(executable, process); role != desktopUnknown {
		return role
	}
	if isDesktopTestPeer(process) {
		return desktopWindow
	}
	if role := devDesktopFixtureRole(process); role != desktopUnknown {
		return role
	}
	d.mu.Lock()
	fixture := d.fixtureRunner
	d.mu.Unlock()
	if fixture.PID != 0 && fixtureDescendant(process, fixture) {
		return fixtureRole(process.FirstArg)
	}
	return desktopUnknown
}

// EnableDesktopFixture is called by the in-process desktop E2E harness.
// A running app cannot enable it through IPC or launch arguments.
func (d *Daemon) EnableDesktopFixture() {
	runner, ok := ipc.LookupProcess(os.Getpid())
	if ok && strings.HasSuffix(filepath.Base(runner.Executable), "e2e.test") {
		d.mu.Lock()
		d.fixtureRunner = runner
		d.mu.Unlock()
	}
}

func fixtureDescendant(process, runner ipc.ProcessIdentity) bool {
	for depth := 0; depth < 12 && process.Parent > 1 && process.Birth >= runner.Birth; depth++ {
		parent, ok := ipc.LookupProcess(process.Parent)
		if !ok || parent.Birth > process.Birth {
			return false
		}
		if parent.PID == runner.PID {
			return parent.Birth == runner.Birth && parent.Executable == runner.Executable
		}
		process = parent
	}
	return false
}

func fixtureRole(argument string) desktopRole {
	switch argument {
	case "notify", "notify-launch", "notify-chain":
		return desktopNotify
	case "apply-update", "install-compat", "wait-daemon":
		return desktopMigration
	case "", "window":
		return desktopWindow
	default:
		if strings.HasPrefix(argument, "--") {
			return desktopWindow
		}
		return desktopUnknown
	}
}

func verifyDesktopRole(executable string, process ipc.ProcessIdentity) desktopRole {
	window := executable
	if runtime.GOOS == "darwin" {
		path := filepath.ToSlash(executable)
		if strings.HasSuffix(path, ".app/Contents/MacOS/ohtty") && strings.Contains(path, "/Contents/Helpers/") {
			window = filepath.Clean(filepath.Join(executable, "../../../../../MacOS/ohtty"))
		}
	}
	mainApplication := sameExecutable(window, process.Executable)
	if !mainApplication && !sameExecutable(executable, process.Executable) {
		return desktopUnknown
	}
	switch process.FirstArg {
	case "notify", "notify-launch", "notify-chain":
		return desktopNotify
	case "install-compat", "apply-update", "wait-daemon":
		return desktopMigration
	case "window":
		if mainApplication {
			return desktopWindow
		}
	default:
		if mainApplication && (process.FirstArg == "" || strings.HasPrefix(process.FirstArg, "-")) {
			return desktopWindow
		}
	}
	return desktopUnknown
}

func sameExecutable(a, b string) bool {
	left, err := os.Stat(a)
	right, rightErr := os.Stat(b)
	return err == nil && rightErr == nil && os.SameFile(left, right)
}

func (r desktopRole) allows(op string) bool {
	switch r {
	case desktopWindow, desktopDaemon:
		return true
	case desktopNotify:
		return op == "notifyEvent" || op == "notifyExternalEvent" || op == "notifyTestEvent"
	case desktopHostNotify:
		return op == "notifyEvent"
	case desktopMigration:
		return op == "updateProcess" || op == "shutdown" || op == "list"
	default:
		return false
	}
}

func (d *Daemon) authenticatedHostNotify(pid int, request ipc.Control) bool {
	process, ok := ipc.LookupProcess(pid)
	if !ok || request.Hook.Agent != "qwen-code" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	term := d.terminals[request.PaneID]
	return term != nil && term.host != nil && term.host.identity.PID == pid &&
		term.host.identity.Birth == process.Birth && term.instance == request.Hook.Instance
}
