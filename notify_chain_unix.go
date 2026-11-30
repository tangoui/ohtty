//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

func invokeOriginal(args []string) int {
	path, err := exec.LookPath(args[0])
	if err != nil {
		return 127
	}
	if err := syscall.Exec(path, args, os.Environ()); err != nil {
		return 126
	}
	return 0
}
