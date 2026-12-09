//go:build darwin || linux

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestLoginPathCachesSuccessAndReportsTimeout(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "login")
	t.Setenv("OHTTY_TEST_LOGIN_PATH", "/first")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf 'ohtty-login-path=%s\\n' \"$OHTTY_TEST_LOGIN_PATH\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := loginPath(shell, false); err != nil || got != "/first" {
		t.Fatalf("initial path %q: %v", got, err)
	}
	t.Setenv("OHTTY_TEST_LOGIN_PATH", "/second")
	if got, err := loginPath(shell, false); err != nil || got != "/first" {
		t.Fatalf("cached path %q: %v", got, err)
	}
	if got, err := loginPath(shell, true); err != nil || got != "/second" {
		t.Fatalf("refreshed path %q: %v", got, err)
	}
	// A deadline in the past exercises the timeout response without waiting for a shell.
	expired, stop := context.WithTimeout(t.Context(), 0)
	defer stop()
	if _, err := readLoginPath(expired, shell); err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("timeout error: %v", err)
	}
}

func TestAgentLookupUsesLoginShell(t *testing.T) {
	dir := t.TempDir()
	shell := filepath.Join(dir, "login")
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf '\\nohtty-login-path=%s\\n' \"$OHTTY_TEST_LOGIN_PATH\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(bin, "codex")
	if err := os.WriteFile(codex, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("SHELL", shell)
	t.Setenv("OHTTY_TEST_LOGIN_PATH", bin)
	opts, display, err := commandOptions(dir, model.Command{Kind: model.Codex})
	if err != nil || opts.Path != codex || display != "codex" {
		t.Fatalf("login PATH unresolved: %+v, %q, %v", opts, display, err)
	}
	if _, _, err := commandOptions(dir, model.Command{Kind: model.Claude}); err == nil || !strings.Contains(err.Error(), "claude --version") {
		t.Fatalf("missing agent did not show installation help: %v", err)
	}
}
