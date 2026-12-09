package window

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The child records argv after both the interactive shell and Windows' native
// command-line parser have handled the pasted text.
func TestPastePathsArgvHelper(t *testing.T) {
	dest := os.Getenv("OHTTY_TEST_PASTE_ARGV")
	if dest == "" {
		return
	}
	i := slices.Index(os.Args, "--")
	if i < 0 {
		t.Fatal("missing argument separator")
	}
	data, err := json.Marshal(os.Args[i+1:])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPastePathsWindowsShellRoundTrip(t *testing.T) {
	files := []string{`C:\Users\me\My Shot.png`, "C:\\it's & (1) %OHTTY_PASTE_VAR% $env:OHTTY_PASTE_VAR `file.png", `C:\100%\`, `C:\wild! ^name.png`}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	shells := []string{"powershell.exe", "cmd.exe"}
	if _, err := exec.LookPath("pwsh.exe"); err == nil {
		shells = append(shells, "pwsh.exe")
	}
	for _, name := range shells {
		t.Run(name, func(t *testing.T) {
			shell, _ := identifyPathShell(name, true)
			paths := slices.Clone(files)
			if shell == cmdShell {
				paths = append(paths, `C:\tail dir\`)
			}
			dest := filepath.Join(t.TempDir(), "argv.json")
			line := shellPath(exe, shell) + " " + shellPath("-test.run=TestPastePathsArgvHelper", shell) + " -- " + pastePaths(paths, shell)
			var cmd *exec.Cmd
			if shell == cmdShell {
				cmd = exec.CommandContext(t.Context(), name, "/d", "/q", "/v:off")
				cmd.Stdin = strings.NewReader(line + "\r\nexit\r\n")
			} else {
				cmd = exec.CommandContext(t.Context(), name, "-NoProfile", "-NonInteractive", "-Command", "& "+line)
			}
			cmd.Env = append(os.Environ(), "OHTTY_TEST_PASTE_ARGV="+dest, "OHTTY_PASTE_VAR=expanded")
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, output)
			}
			data, err := os.ReadFile(dest)
			if err != nil {
				t.Fatalf("%v: %s", err, output)
			}
			var got []string
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, paths) {
				t.Fatalf("argv = %q, want %q", got, paths)
			}
		})
	}
}
