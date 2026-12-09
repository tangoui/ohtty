package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/sys/pty"
)

// npmLauncherFile is the launcher npm's cmd-shim writes for a global package.
const npmLauncherFile = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n\r\n" +
	"IF EXIST \"%dp0%\\node.exe\" (\r\n  SET \"_prog=%dp0%\\node.exe\"\r\n) ELSE (\r\n  SET \"_prog=node\"\r\n  SET PATHEXT=%PATHEXT:;.JS;=;%\r\n)\r\n\r\n" +
	"endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & \"%_prog%\"  \"%dp0%\\node_modules\\@acme\\tool\\bin\\tool.js\" %*\r\n"

// npmInstall lays out a global npm install of tool in dir: the Git Bash
// script, the Windows launcher and the package's script.
func npmInstall(t *testing.T, dir, script string) string {
	t.Helper()
	main := filepath.Join(dir, "node_modules", "@acme", "tool", "bin", "tool.js")
	if err := os.MkdirAll(filepath.Dir(main), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"tool": "#!/bin/sh\nexec node \"$basedir/node_modules/@acme/tool/bin/tool.js\" \"$@\"\n", "tool.cmd": npmLauncherFile} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(main, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	return main
}

func TestLaunchableRunsNpmLauncherScript(t *testing.T) {
	dir, nodeDir := t.TempDir(), t.TempDir()
	main := npmInstall(t, dir, "")
	node := filepath.Join(nodeDir, "node.exe")
	if err := os.WriteFile(node, nil, 0600); err != nil {
		t.Fatal(err)
	}
	notify := `notify=["C:\\App's\\ohtty.exe","notify-chain","turn-ended"]`
	// A pane stored before the launcher was found: the Git Bash script.
	stored := filepath.Join(dir, "tool")
	got := launchable(pty.Options{Path: stored, Args: []string{stored, "-c", notify}, Env: []string{"PATH=" + nodeDir}})
	want := []string{node, main, "-c", notify}
	if !strings.EqualFold(got.Path, node) || len(got.Args) != len(want) || !strings.EqualFold(got.Args[0], node) || !slices.Equal(got.Args[1:], want[1:]) {
		t.Fatalf("launch = %q %q, want %q", got.Path, got.Args, want)
	}

	// A node.exe next to the launcher wins, as in the launcher itself.
	local := filepath.Join(dir, "node.exe")
	if err := os.WriteFile(local, nil, 0600); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(dir, "tool.cmd")
	got = launchable(pty.Options{Path: launcher, Args: []string{launcher}, Env: []string{"PATH=" + nodeDir}})
	if !strings.EqualFold(got.Path, local) || len(got.Args) != 2 || got.Args[1] != main {
		t.Fatalf("launch next to node.exe = %q %q", got.Path, got.Args)
	}
}

func TestLaunchableKeepsOtherCommands(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "build.cmd")
	if err := os.WriteFile(own, []byte("@echo building %*\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, o := range []pty.Options{
		{Path: own, Args: []string{own, "a b"}},
		{Path: "cmd.exe", Args: []string{"cmd"}},
		{Path: filepath.Join(dir, "missing"), Args: []string{"missing"}},
	} {
		if got := launchable(o); got.Path != o.Path || !slices.Equal(got.Args, o.Args) {
			t.Errorf("launchable(%q) = %q %q", o.Path, got.Path, got.Args)
		}
		if err := launchProblem(o); err != nil {
			t.Errorf("launchProblem(%q) = %v", o.Path, err)
		}
	}
}

// claudeLauncher is the launcher npm writes for Claude Code, which ships a
// native executable instead of a script.
const claudeLauncher = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n" +
	"\"%dp0%\\node_modules\\@anthropic-ai\\claude-code\\bin\\claude.exe\"   %*\r\n"

func TestLaunchableRunsNativeProgramOfNpmLauncher(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{"claude": "#!/bin/sh\n", "claude.cmd": claudeLauncher} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	program := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
	stored := filepath.Join(dir, "claude")
	o := pty.Options{Path: stored, Args: []string{stored, "--model", `say="a & b"`}}

	// An interrupted update renamed the executable away: say so before a
	// terminal opens on cmd.exe's message.
	err := launchProblem(o)
	if err == nil || !strings.Contains(err.Error(), program) || !strings.Contains(err.Error(), "claude") {
		t.Fatalf("missing program: %v", err)
	}
	for _, language := range []i18n.Language{i18n.Chinese, i18n.English} {
		if text := i18n.T(language, "backend.launcherTargetMissing", "program", "claude", "path", program); text == "backend.launcherTargetMissing" || !strings.Contains(text, program) {
			t.Errorf("%s message = %q", language, text)
		}
	}

	if err := os.MkdirAll(filepath.Dir(program), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := launchProblem(o); err != nil {
		t.Fatalf("installed program: %v", err)
	}
	got := launchable(o)
	want := []string{program, "--model", `say="a & b"`}
	if got.Path != program || !slices.Equal(got.Args, want) {
		t.Fatalf("launch = %q %q, want %q", got.Path, got.Args, want)
	}
}

// An npm launcher started in a terminal gets its arguments exactly as
// given, quotes included, which cmd.exe would not keep.
func TestNpmLauncherInTerminalKeepsArguments(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node.js is not installed")
	}
	dir := t.TempDir()
	npmInstall(t, dir, "process.stdout.write('ARGS' + JSON.stringify(process.argv.slice(2)) + 'END\\n')\n")
	notify := `notify=["C:\\App's\\ohtty.exe","notify-chain","turn-ended"]`
	stored := filepath.Join(dir, "tool")
	p, err := startPTY(pty.Options{Path: stored, Args: []string{stored, "-c", notify, "a b", `say="a & b"`}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var out strings.Builder
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			out.Write(buf[:n])
			if err != nil || strings.Contains(out.String(), "END") {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("no output: %q", out.String())
	}
	// ConPTY may wrap long lines; compare without the line breaks it adds.
	flat := strings.NewReplacer("\r", "", "\n", "").Replace(out.String())
	want := `ARGS["-c","notify=[\"C:\\\\App's\\\\ohtty.exe\",\"notify-chain\",\"turn-ended\"]","a b","say=\"a & b\""]END`
	if !strings.Contains(flat, want) {
		t.Fatalf("arguments = %q, want %q", flat, want)
	}
}
