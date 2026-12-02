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
