package app

import (
	"github.com/tangoui/ohtty/internal/core/envscrub"
	"os"
	"os/exec"
)

func invokeOriginal(args []string) int {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = envscrub.Environ()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if ex, ok := err.(*exec.ExitError); ok {
			return ex.ExitCode()
		}
		return 127
	}
	return 0
}
