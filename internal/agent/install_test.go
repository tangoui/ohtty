package agent

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type toolMetadataTransport func(*http.Request) (*http.Response, error)

func (f toolMetadataTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestToolHomebrewUpdateUsesReleaseMetadata(t *testing.T) {
	client := &http.Client{Transport: toolMetadataTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != "https://formulae.brew.sh/api/cask/codex.json" {
			t.Fatalf("unexpected version source %s", request.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"version":"0.173.0"}`))}, nil
	})}
	path := filepath.Join(t.TempDir(), "Caskroom", "codex", "0.172.0", "codex")
	got := LatestVersion(context.Background(), client, Instance{AgentID: "codex", Version: "0.172.0", Source: "brew-cask", RealPath: path})
	if got != "0.173.0" {
		t.Fatalf("available Homebrew release = %q", got)
	}
}

func TestToolCleanupListsOnlyOwnedData(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, ".codex")
	if err := os.MkdirAll(filepath.Join(store, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "config.toml"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "auth.json"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	got := ToolDataPaths("codex", root)
	if len(got) != 2 || got[0].Path != filepath.Join(store, "config.toml") || got[1].Path != filepath.Join(store, "sessions") {
		t.Fatalf("cleanup paths = %+v", got)
	}
}

func TestToolUninstallRemovesOnlyConfirmedData(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses the POSIX fake package manager")
	}
	home := t.TempDir()
	directory := filepath.Join(home, ".codex")
	if err := os.MkdirAll(filepath.Join(directory, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.toml", "auth.json"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := runToolUninstall(home, "codex", "sessions", []string{"/bin/sh", "-c", "exit 1"}); err == nil {
		t.Fatal("failed uninstall reported success")
	}
	if _, err := os.Stat(filepath.Join(directory, "sessions")); err != nil {
		t.Fatalf("failed package operation removed history: %v", err)
	}
	if err := runToolUninstall(home, "codex", "sessions", []string{"/bin/sh", "-c", "exit 0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, "sessions")); !os.IsNotExist(err) {
		t.Fatalf("confirmed history still exists: %v", err)
	}
	for _, name := range []string{"config.toml", "auth.json"} {
		if _, err := os.Stat(filepath.Join(directory, name)); err != nil {
			t.Fatalf("unselected %s removed: %v", name, err)
		}
	}
}

func TestToolUpgradeSourceMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "node_modules", "unrelated", "bin", "codex")
	result, err := PlanToolOperation(ToolRequest{AgentID: "codex", Action: "update"}, Instance{AgentID: "codex", Path: path, RealPath: path, Fingerprint: "old", Source: "npm"}, nil)
	if err == nil || result.Executable != "" {
		t.Fatalf("allowed mismatched package: %+v", result)
	}
}

func TestToolUninstallInventory(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "node_modules", "@openai", "codex", "bin", "codex.js")
	npm := filepath.Join(root, "npm")
	result, err := PlanToolOperation(ToolRequest{AgentID: "codex", Action: "uninstall"}, Instance{AgentID: "codex", Path: path, RealPath: path, Fingerprint: "exact", Source: "npm"}, func(_ string) string { return npm })
	if err != nil {
		t.Fatal(err)
	}
	if result.Executable != npm || strings.Join(result.Args, " ") != "uninstall --global @openai/codex" || result.Fingerprint != "exact" {
		t.Fatalf("plan = %+v", result)
	}
}
