//go:build darwin || linux

package daemon

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"golang.org/x/sys/unix"
)

func detachHost(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func processKey(pid int) string {
	if pid <= 1 {
		return ""
	}
	cmd := exec.Command("/bin/ps", "-p", strconv.Itoa(pid), "-o", "lstart=,stat=")
	cmd.Env = append(envscrub.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	parts := strings.Fields(string(out))
	if err != nil || len(parts) < 2 || strings.HasPrefix(parts[len(parts)-1], "Z") {
		return ""
	}
	return strings.Join(parts[:len(parts)-1], " ")
}

func lockHost(profile ipc.Profile) (func(), error) {
	return lockHostFile(filepath.Join(profile.Root, profile.Socket+".lock"), false)
}

func lockHostFile(path string, wait bool) (func(), error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	mode := unix.LOCK_EX
	if !wait {
		mode |= unix.LOCK_NB
	}
	for {
		err = unix.Flock(fd, mode)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		unix.Close(fd)
		return nil, err
	}
	return func() { _ = unix.Close(fd) }, nil
}
