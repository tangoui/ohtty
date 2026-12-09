package app

import (
	"encoding/json"
	"os"
	"os/exec"

	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/model"
)

func notifyChain(args []string, host model.TerminalHost) int {
	// Codex appends its JSON payload to the configured argv.
	if len(args) < 2 {
		return 2
	}
	if executable, err := os.Executable(); err == nil {
		cmd := exec.Command(executable, "notify", "codex", args[len(args)-1])
		cmd.Env = envscrub.Environ()
		if host != (model.TerminalHost{}) {
			data, _ := json.Marshal(host)
			cmd.Env = append(cmd.Env, carriedTerminalHost+"="+string(data))
		}
		if cmd.Start() == nil {
			_ = cmd.Process.Release()
		}
	}
	return invokeOriginal(args)
}
