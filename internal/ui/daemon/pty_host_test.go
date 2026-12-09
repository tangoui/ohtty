package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func TestPTYHostSpecHidesCommandsFromProcessArguments(t *testing.T) {
	root := t.TempDir()
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	pane := model.Pane{ID: "second-pane", Command: model.Command{Kind: model.Shell}}
	first := ipc.HostProfile(profile, "first-pane")
	second := ipc.HostProfile(profile, pane.ID)
	if first == second || second.Root != profile.Root || second.Socket == "" {
		t.Fatalf("host endpoint is not unique within its profile: %+v", second)
	}
	if got := hostArguments(profile, pane.ID, "Project"); len(got) != 5 || got[0] != "pty-host" ||
		filepath.Clean(got[1]) != root || got[2] != pane.ID || got[3] != "Project" {
		t.Fatalf("unexpected process arguments: %q", got)
	}
}

func TestTerminalRecoveryPolicy(t *testing.T) {
	pane := model.Pane{Command: model.Command{Kind: model.Shell}}
	settings := model.Settings{}
	if command, pending := restoreCommand(pane, "pnpm dev", settings); command.Kind != model.Shell || pending != "pnpm dev" {
		t.Fatalf("default mode = %+v, %q", command, pending)
	}
	settings.RestoreCommands = "all"
	if command, pending := restoreCommand(pane, "pnpm dev", settings); command.Kind != model.Custom || pending != "" {
		t.Fatalf("automatic mode = %+v, %q", command, pending)
	}
	for _, line := range []string{"pnpm dev && touch later", "git push", "rm -f temp", "pnpm dev | sed -e example"} {
		if command, pending := restoreCommand(pane, line, settings); command.Kind != model.Shell || pending != line {
			t.Errorf("submitted unsupported command %q", line)
		}
	}
	settings.ExcludeRestore = []string{"pnpm"}
	if command, pending := restoreCommand(pane, "pnpm dev", settings); command.Kind != model.Shell || pending != "pnpm dev" {
		t.Fatalf("exclusion was ignored: %+v, %q", command, pending)
	}
	settings.RestoreCommands = "ask"
	pane.Command.Kind = model.Claude
	if command, pending := restoreCommand(pane, "", settings); command.Kind != model.Shell || pending != "claude --continue" {
		t.Fatalf("ask mode = %+v, %q", command, pending)
	}
}
