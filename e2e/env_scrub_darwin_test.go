package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/envscrub"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/automation"
)

func TestE2EAgentEnvironmentScrub(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" {
		t.Skip("set TANGO_E2E=1")
	}
	root, err := os.MkdirTemp("", "ohtty-env-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "ohtty")
	if out, err := exec.Command("go", "build", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build ohtty: %v\n%s", err, out)
	}
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(root, "claude")
	const probe = `
if /usr/bin/env | /usr/bin/grep -Eq '^(CLAUDECODE|CLAUDE_PID|CODEX_(THREAD_ID|SESSION_ID|TOOL_CALL_ID|CI)|TERM_SESSION_ID|__CFBundleIdentifier)=|^(CLAUDE_CODE_|CLAUDE_AGENT_SDK_|CODEX_SANDBOX|CODEX_MANAGED_|ORCA_|TERM_PROGRAM|ITERM_|GHOSTTY_|OTTY_|MINCODE_)'; then
    printf '%s\n' MARKERS_LEAKED
elif [ "$OHTTY_FIXTURE_PATH" = preserved ] && [ "$CODEX_HOME" = "$HOME/codex" ] && [ "$CLAUDE_CONFIG_DIR" = "$HOME/claude" ] && [ "$SSH_AUTH_SOCK" = "$HOME/ssh.sock" ] && [ "$LANG" = C ] && command -v claude >/dev/null; then
    printf '%s\n' CLEAN_CHILD_ENVIRONMENT
fi
`
	if err := os.WriteFile(fixture, []byte("#!/bin/sh\n"+probe+"exec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	daemon := exec.Command(binary, "daemon", "--data-dir", root)
	daemon.Env = append(envscrub.Environ(),
		"HOME="+home, "ZDOTDIR="+home, "SHELL=/bin/bash", "PATH="+root+":/usr/bin:/bin",
		"LANG=C", "CODEX_HOME="+filepath.Join(home, "codex"), "CLAUDE_CONFIG_DIR="+filepath.Join(home, "claude"),
		"SSH_AUTH_SOCK="+filepath.Join(home, "ssh.sock"), "OHTTY_FIXTURE_PATH=preserved",
		"CLAUDECODE=1", "CLAUDE_CODE_CHILD_SESSION=1", "CLAUDE_CODE_MESSAGING_TOKEN=fixture", "CLAUDE_PID=12", "CLAUDE_AGENT_SDK_VERSION=fixture",
		"ORCA_TERMINAL_HANDLE=fixture", "CODEX_THREAD_ID=fixture", "CODEX_SESSION_ID=fixture", "CODEX_TOOL_CALL_ID=fixture", "CODEX_CI=1",
		"CODEX_SANDBOX_NETWORK_DISABLED=1", "CODEX_MANAGED_TEST=1", "__CFBundleIdentifier=fixture",
		"ITERM_SESSION_ID=fixture", "TERM_PROGRAM=fixture", "TERM_SESSION_ID=fixture", "GHOSTTY_RESOURCES_DIR=fixture", "OTTY_PANE_ID=fixture", "MINCODE_PROJECT=fixture")
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = daemon.Process.Kill(); _ = daemon.Wait() }()
	remote := waitRenameIPC(t, profile)
	defer remote.Close()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_ = remote.Call(ctx, ipc.Control{Op: "shutdownAll"}, nil)
	}()
	for _, kind := range []model.CommandKind{model.Claude, model.Shell} {
		var pane ipc.Result
		if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: root, Command: model.Command{Kind: kind}}, &pane); err != nil {
			t.Fatal(err)
		}
		stream, err := remote.Attach(t.Context(), pane.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		if kind == model.Shell {
			// Source the check from a file so the terminal echo cannot satisfy it.
			if err := os.WriteFile(filepath.Join(root, "check-env.sh"), []byte(probe), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := stream.Write([]byte(". ./check-env.sh\n")); err != nil {
				t.Fatal(err)
			}
		}
		display := requirePTYText(t, stream, "CLEAN_CHILD_ENVIRONMENT")
		if strings.Contains(display, "MARKERS_LEAKED") {
			t.Fatalf("%s retained inherited markers", kind)
		}
		stream.Close()
	}
}
