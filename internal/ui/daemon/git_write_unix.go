//go:build darwin || linux

package daemon

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func tryGitWriteLock(path string) (func(), bool, error) {
	unlock, err := lockHostFile(path, false)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return nil, true, nil
	}
	return unlock, false, err
}

func configureGitWriteProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		if errors.Is(err, unix.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

func gitFileIdentity(info os.FileInfo, _ *os.File) string {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
	}
	return ""
}
