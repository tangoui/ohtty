//go:build darwin || linux

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tangoui/ohssh/internal/model"
)

func TestAgentLookupUsesLoginShell(t *testing.T) {
	dir := t.TempDir()
	shell := filepath.Join(dir, "login")
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf '\\nohssh-login-path=%s\\n' \"$OHSSH_TEST_LOGIN_PATH\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(bin, "codex")
	if err := os.WriteFile(codex, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("SHELL", shell)
	t.Setenv("OHSSH_TEST_LOGIN_PATH", bin)
	opts, display, err := commandOptions(dir, model.Command{Kind: model.Codex})
	if err != nil || opts.Path != codex || display != "codex" {
		t.Fatalf("login PATH unresolved: %+v, %q, %v", opts, display, err)
	}
	if _, _, err := commandOptions(dir, model.Command{Kind: model.Claude}); err == nil || !strings.Contains(err.Error(), "claude --version") {
		t.Fatalf("missing agent did not show installation help: %v", err)
	}
}
