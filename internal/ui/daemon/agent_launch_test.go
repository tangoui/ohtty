package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestAgentAttentionFallback(t *testing.T) {
	if got := commandAgent("qwen --model qwen3"); got != "qwen-code" {
		t.Fatalf("detected %q", got)
	}
}

func TestTerminalLaunchCatalogCommand(t *testing.T) {
	dir := t.TempDir()
	program := "kiro-cli"
	if runtime.GOOS == "windows" {
		// Windows starts only files with an executable extension.
		program += ".exe"
	}
	binary := filepath.Join(dir, program)
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	options, title, err := commandOptions(dir, model.Command{Kind: "agent", AgentName: "kiro"})
	if err != nil || !strings.EqualFold(options.Path, binary) || len(options.Args) != 3 || !strings.EqualFold(options.Args[0], binary) ||
		!slices.Equal(options.Args[1:], []string{"chat", "--tui"}) || title != "kiro-cli" {
		t.Fatalf("catalog command: %+v %q %v", options, title, err)
	}
}
