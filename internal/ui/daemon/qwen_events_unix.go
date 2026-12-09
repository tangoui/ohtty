//go:build darwin || linux

package daemon

import (
	"os"
	"path/filepath"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"golang.org/x/sys/unix"
)

func attachQwenEvents(profile ipc.Profile, pane string, config *hostConfig) func() {
	if !config.QwenEvents {
		return func() {}
	}
	dir, err := os.MkdirTemp(profile.Root, "qwen-event-")
	if err != nil {
		return func() {}
	}
	path := filepath.Join(dir, "stream")
	if err := unix.Mkfifo(path, 0600); err != nil {
		_ = os.Remove(dir)
		return func() {}
	}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return func() {}
	}
	pipe := os.NewFile(uintptr(fd), path)
	config.Options.Args = append(config.Options.Args, "--json-file", path)
	config.Options.Env = append(config.Options.Env, "OHTTY_QWEN_MANAGED_RESULT=1")
	session, instance := config.Session, config.Instance
	go readQwenEvents(pipe, profile, pane, session, instance)
	return func() {
		_ = pipe.Close()
		_ = os.RemoveAll(dir)
	}
}
