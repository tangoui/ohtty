//go:build darwin || linux

package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"time"
)

func controllingTTY() string {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-o", "tty=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		return ""
	}
	return ttyPath(string(out))
}
