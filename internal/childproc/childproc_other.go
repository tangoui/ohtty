//go:build !windows

package childproc

import "os/exec"

func background(*exec.Cmd) {}
