package main

import (
	"os"
	"os/exec"

	"github.com/tangoui/ohtty/internal/envscrub"
)

func notifyChain(args []string) int {
	// Codex appends its JSON payload to the configured argv.
	if len(args) < 2 {
		return 2
	}
	if executable, err := os.Executable(); err == nil {
		cmd := exec.Command(executable, "notify", "codex", args[len(args)-1])
		cmd.Env = envscrub.Environ()
		if cmd.Start() == nil {
			_ = cmd.Process.Release()
		}
	}
	return invokeOriginal(args)
}
