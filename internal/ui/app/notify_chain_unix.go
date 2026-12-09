//go:build !windows

package app

import (
	"github.com/tangoui/ohtty/internal/core/envscrub"
	"os/exec"
	"syscall"
)

func invokeOriginal(args []string) int {
	path, err := exec.LookPath(args[0])
	if err != nil {
		return 127
	}
	if err := syscall.Exec(path, args, envscrub.Environ()); err != nil {
		return 126
	}
	return 0
}
