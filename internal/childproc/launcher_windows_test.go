package childproc

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// npmLauncher is the launcher npm's cmd-shim writes for a global package.
const npmLauncher = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n\r\n" +
	"IF EXIST \"%dp0%\\node.exe\" (\r\n  SET \"_prog=%dp0%\\node.exe\"\r\n) ELSE (\r\n  SET \"_prog=node\"\r\n  SET PATHEXT=%PATHEXT:;.JS;=;%\r\n)\r\n\r\n" +
	"endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & \"%_prog%\"  \"%dp0%\\node_modules\\@acme\\tool\\bin\\tool.js\" %*\r\n"

// A background program started from the path stored for an npm package
// (its Git Bash script) gets its arguments exactly as given, as the Codex
// hook flags need: cmd.exe would cut them at the ampersands.
func TestCommandContextRunsNpmLauncher(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node.js is not installed")
	}
	dir := t.TempDir()
	main := filepath.Join(dir, "node_modules", "@acme", "tool", "bin", "tool.js")
	if err := os.MkdirAll(filepath.Dir(main), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"tool":     "#!/bin/sh\n",
		"tool.cmd": npmLauncher,
		main:       "process.stdout.write(JSON.stringify(process.argv.slice(2)))\n",
	} {
		if !filepath.IsAbs(name) {
			name = filepath.Join(dir, name)
		}
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hook := `hooks.Stop=[{hooks=[{type="command",command="set \u0022OHTTY_HOOK_SOURCE=launch\u0022&& \u0022C:\u005CApp's\u005Cohtty.exe\u0022 notify codex",timeout=2}]}]`
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	args := []string{"-c", hook, `say="a & b"`}
	out, err := CommandContext(ctx, nil, filepath.Join(dir, "tool"), args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(out, &got); err != nil || !slices.Equal(got, args) {
		t.Fatalf("arguments = %s, want %q", out, args)
	}
}

func TestLauncherKeepsOtherCommands(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "build.cmd")
	if err := os.WriteFile(own, []byte("@echo building %*\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{own, "cmd.exe", filepath.Join(dir, "missing")} {
		if got, args := Launcher(path, []string{"a b"}, nil); got != path || !slices.Equal(args, []string{"a b"}) {
			t.Errorf("Launcher(%q) = %q %q", path, got, args)
		}
		if missing := MissingProgram(path, nil); missing != "" {
			t.Errorf("MissingProgram(%q) = %q", path, missing)
		}
	}
}
