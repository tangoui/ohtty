package codex

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain lets a copy of the test binary stand in for ohtty: with
// OHTTY_TEST_RECORD set it appends its arguments and stdin to that file.
func TestMain(m *testing.M) {
	if out := os.Getenv("OHTTY_TEST_RECORD"); out != "" {
		in, _ := io.ReadAll(os.Stdin)
		f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err == nil {
			_, _ = f.WriteString(strings.Join(os.Args[1:], " ") + "|" + string(in) + "\n")
			f.Close()
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Codex runs a hook command in the session's shell: PowerShell (pwsh or
// Windows PowerShell), or cmd. The command reaches ohtty from each with its
// arguments and the event on stdin, wherever ohtty is installed.
func TestTerminalHookCommandRunsInWindowsShells(t *testing.T) {
	dir := t.TempDir()
	if hooks := terminalHookCommands(filepath.Join(dir, "ohtty.exe")); len(hooks) != 5 ||
		hooks[0].Key != `C:\<session-flags>\config.toml:session_start:0:0` || hooks[0].SourcePath != `C:\<session-flags>\config.toml` {
		t.Fatalf("hooks = %+v", hooks)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	shells := [][]string{{"cmd.exe", "/c"}, {"powershell.exe", "-NoProfile", "-Command"}}
	if pwsh, err := exec.LookPath("pwsh"); err == nil {
		shells = append(shells, []string{pwsh, "-NoProfile", "-Command"})
	}
	out := filepath.Join(dir, "out.txt")
	for _, name := range []string{"plain", "App dir", "App's (x86) dir"} {
		executable := filepath.Join(dir, name, "ohtty.exe")
		if err := os.MkdirAll(filepath.Dir(executable), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(executable, program, 0700); err != nil {
			t.Fatal(err)
		}
		command := terminalHookCommand(executable)
		if command == "" {
			// No form without quotes: Codex keeps its notify chain.
			t.Logf("%s: no hook command", name)
			continue
		}
		for _, shell := range shells {
			_ = os.Remove(out)
			cmd := exec.Command(shell[0], append(shell[1:], command)...)
			cmd.Env = append(os.Environ(), "OHTTY_TEST_RECORD="+out)
			cmd.Stdin = strings.NewReader(`{"hook_event_name":"Stop"}`)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s in %s: %v %s", name, shell[0], err, output)
			}
			got, _ := os.ReadFile(out)
			if want := `notify-launch codex|{"hook_event_name":"Stop"}` + "\n"; string(got) != want {
				t.Fatalf("%s in %s: %q ran %q, want %q", name, shell[0], command, got, want)
			}
		}
	}
}
