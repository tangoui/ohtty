package app

import (
	"encoding/json"
	"os"
	"regexp"
	"runtime"
	"strings"
	"unicode"

	"github.com/tangoui/ohtty/internal/core/appenv"
	"github.com/tangoui/ohtty/internal/core/model"
)

const carriedTerminalHost = "OHTTY_NOTIFY_TERMINAL_HOST"

var bundleIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*(\.[A-Za-z0-9][A-Za-z0-9-]*)+$`)

func captureTerminalHost(env func(string) (string, bool), tty, cwd string) model.TerminalHost {
	value := func(key string) string {
		v, _ := env(key)
		return v
	}
	workspace := value("ORCA_WORKSPACE_ID")
	if workspace == "" {
		workspace = value("ORCA_WORKTREE_ID")
	}
	return (model.TerminalHost{
		BundleID: value("__CFBundleIdentifier"), Program: value("TERM_PROGRAM"),
		SessionID: value("TERM_SESSION_ID"), ITermSessionID: value("ITERM_SESSION_ID"),
		OrcaTerminal: value("ORCA_TERMINAL_HANDLE"), OrcaSession: value("ORCA_SESSION_ID"),
		OrcaWorkspace: workspace, OrcaHost: value("ORCA_PANE_KEY") != "" || value("ORCA_CLI_COMMAND") != "", TTY: tty, CWD: cwd,
	}).Validated()
}

func notificationHookHost(args []string) model.TerminalHost {
	if len(args) < 2 || (args[1] != "notify" && args[1] != "notify-chain") {
		return model.TerminalHost{}
	}
	for _, key := range []string{"IPC_ENDPOINT", "PANE_ID", "SESSION_ID", "PANE_INSTANCE", "HOOK_SOURCE"} {
		if appenv.Value(os.LookupEnv, key) != "" {
			return model.TerminalHost{}
		}
	}
	if args[1] == "notify" {
		var host model.TerminalHost
		if raw, ok := os.LookupEnv(carriedTerminalHost); ok {
			_ = os.Unsetenv(carriedTerminalHost)
			if json.Unmarshal([]byte(raw), &host) == nil {
				return host.Validated()
			}
		}
	}
	cwd, _ := os.Getwd()
	return captureTerminalHost(os.LookupEnv, controllingTTY(), cwd)
}

func terminalBundleID(host model.TerminalHost) string {
	if host.Orca() {
		return model.OrcaBundleID
	}
	if len(host.BundleID) <= 255 && bundleIdentifier.MatchString(host.BundleID) {
		return host.BundleID
	}
	switch strings.ToLower(host.Program) {
	case "apple_terminal":
		return "com.apple.Terminal"
	case "iterm.app", "iterm2":
		return "com.googlecode.iterm2"
	case "ghostty":
		return "com.mitchellh.ghostty"
	case "warpterminal", "warp":
		return "dev.warp.Warp-Stable"
	case "wezterm":
		return "com.github.wez.wezterm"
	case "vscode":
		return "com.microsoft.VSCode"
	case "kitty":
		return "net.kovidgoyal.kitty"
	}
	return ""
}

func ttyPath(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == "?" || name == "??" || name == "-" {
		return ""
	}
	if strings.HasPrefix(name, "/dev/") {
		return name
	}
	if runtime.GOOS == "darwin" && len(name) > 1 && name[0] == 's' && strings.IndexFunc(name[1:], func(r rune) bool { return !unicode.IsDigit(r) }) == -1 {
		name = "tty" + name
	}
	return "/dev/" + name
}
