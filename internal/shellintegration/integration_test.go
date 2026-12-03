//go:build darwin || linux

package shellintegration

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/tango/sys/pty"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func TestInteractiveShellReportsCommandAndStatus(t *testing.T) {
	for _, name := range []string{"zsh", "bash", "fish"} {
		t.Run(name, func(t *testing.T) {
			command, err := exec.LookPath(name)
			if err != nil {
				t.Skip(err)
			}
			root := t.TempDir()
			env := append(os.Environ(), "HOME="+root, "ZDOTDIR="+root, "XDG_CONFIG_HOME="+root)
			if name == "bash" {
				// Bash reports the whole compound command through its history
				// entry. Give this fixture its own history policy.
				env = append(env, "HISTFILE="+filepath.Join(root, "history"), "HISTSIZE=100", "HISTCONTROL=", "HISTIGNORE=")
			}
			opts := pty.Options{Path: command, Args: []string{command}, Dir: root, Env: env}
			if err := Prepare(root, &opts); err != nil {
				t.Fatal(err)
			}
			process, err := pty.Start(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer process.Close()
			output := make(chan []byte, 1)
			go func() { b, _ := io.ReadAll(process); output <- b }()
			if _, err := io.WriteString(process, "echo 'a;b'; false\nexit\n"); err != nil {
				t.Fatal(err)
			}
			select {
			case b := <-output:
				var events []vt.Event
				term := vt.New(vt.Options{OnEvent: func(e vt.Event) { events = append(events, e) }})
				term.Write(b)
				var start, end, commandLine, dir bool
				for _, event := range events {
					start = start || event.Kind == vt.EventCommandStart
					end = end || (event.Kind == vt.EventCommandEnd && event.HasExitCode && event.ExitCode == 1)
					commandLine = commandLine || (event.Kind == vt.EventCommandLine && strings.Contains(event.CommandLine, "a;b'; false"))
					dir = dir || event.Kind == vt.EventDirectory
				}
				if !(start && end && commandLine && dir) {
					t.Fatalf("events: %+v output: %q", events, bytes.TrimSpace(b))
				}
			case <-time.After(5 * time.Second):
				t.Fatal("shell did not exit")
			}
			if _, err := os.Stat(filepath.Join(root, ".bashrc")); !os.IsNotExist(err) {
				t.Fatal("user rc unexpectedly written")
			}
		})
	}
}

// A macOS terminal starts login shells, so the user's profile (where
// Homebrew and similar tools add themselves to PATH) runs exactly once,
// alongside the interactive rc file and ohtty's own integration.
func TestLoginShellReadsProfileOnce(t *testing.T) {
	for _, tc := range []struct{ name, profile, rc, profileBody string }{
		{"zsh", ".zprofile", ".zshrc", "export OHTTY_TEST_PROFILE=$((OHTTY_TEST_PROFILE+1))\n"},
		{"bash", ".bash_profile", ".bashrc", "export OHTTY_TEST_PROFILE=$((OHTTY_TEST_PROFILE+1))\n[[ -r ~/.bashrc ]] && source ~/.bashrc\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command, err := exec.LookPath(tc.name)
			if err != nil {
				t.Skip(err)
			}
			root := t.TempDir()
			home := filepath.Join(root, "home")
			if err := os.MkdirAll(home, 0700); err != nil {
				t.Fatal(err)
			}
			write := func(name, body string) {
				if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(tc.profile, tc.profileBody)
			write(tc.rc, "export OHTTY_TEST_RC=$((OHTTY_TEST_RC+1))\n")
			env := append(os.Environ(), "HOME="+home, "ZDOTDIR="+home, "XDG_CONFIG_HOME="+home,
				"HISTFILE="+filepath.Join(root, "history"), "OHTTY_TEST_PROFILE=", "OHTTY_TEST_RC=")
			opts := pty.Options{Path: command, Args: []string{command}, Dir: home, Env: env}
			if err := prepare(filepath.Join(root, "state"), &opts, true); err != nil {
				t.Fatal(err)
			}
			process, err := pty.Start(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer process.Close()
			output := make(chan []byte, 1)
			go func() { b, _ := io.ReadAll(process); output <- b }()
			if _, err := io.WriteString(process, "echo \"profile=$OHTTY_TEST_PROFILE rc=$OHTTY_TEST_RC\"\nexit\n"); err != nil {
				t.Fatal(err)
			}
			select {
			case b := <-output:
				var start bool
				term := vt.New(vt.Options{OnEvent: func(e vt.Event) { start = start || e.Kind == vt.EventCommandStart }})
				term.Write(b)
				if !bytes.Contains(b, []byte("profile=1 rc=1")) || !start {
					t.Fatalf("login shell did not read the profile and rc once with integration (start=%t): %q", start, bytes.TrimSpace(b))
				}
			case <-time.After(5 * time.Second):
				t.Fatal("shell did not exit")
			}
		})
	}
}
