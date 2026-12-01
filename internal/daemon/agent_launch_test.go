package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tangoui/ohtty/internal/model"
)

func TestAgentAttentionFallback(t *testing.T) {
	if got := commandAgent("qwen --model qwen3"); got != "qwen-code" {
		t.Fatalf("detected %q", got)
	}
}

func TestTerminalLaunchCatalogCommand(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "kiro-cli")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	options, title, err := commandOptions(dir, model.Command{Kind: "agent", AgentName: "kiro"})
	if err != nil || options.Path != binary || !slices.Equal(options.Args, []string{binary, "chat", "--tui"}) || title != "kiro-cli" {
		t.Fatalf("catalog command: %+v %q %v", options, title, err)
	}
}
