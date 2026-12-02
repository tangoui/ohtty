package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/tango/sys/appctl"
)

const daemonStartupError = "startup-error"

// LaunchServices returns before the helper runs. Give each attempt a private
// place to report errors while the window waits for a working IPC connection.
func startDaemon(ctx context.Context, executable string, profile ipc.Profile) error {
	dir, err := os.MkdirTemp("", "ohtty-startup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	args := append(roleArgs(helper, profile), "--startup-status", dir)
	if err := ctx.Err(); err != nil {
		return nil
	}
	var exited <-chan error
	_, bundleErr := appctl.MainBundlePath()
	if runtime.GOOS == "darwin" && tangoDevBuild && bundleErr != nil {
		// A standalone development build has no helper bundle.
		cmd := exec.Command(executable, args...)
		cmd.Env = append(os.Environ(), "TANGO_AUTOMATION=", "TANGO_AUTOMATION_TOKEN_FILE=")
		if err := cmd.Start(); err != nil {
			return err
		}
		wait := make(chan error, 1)
		go func() { wait <- cmd.Wait() }()
		exited = wait
	} else if err := appctl.LaunchHelper(helperApp, args...); err != nil {
		return err
	}
	deadline := time.NewTimer(25 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	status := filepath.Join(dir, daemonStartupError)
	for {
		if data, err := os.ReadFile(status); err == nil {
			return errors.New(string(data))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-deadline.C:
			return errors.New("等待后台服务启动超时")
		case err := <-exited:
			if data, readErr := os.ReadFile(status); readErr == nil {
				return errors.New(string(data))
			}
			if err != nil {
				return fmt.Errorf("后台服务退出: %w", err)
			}
			// A duplicate can exit because another daemon is already starting.
			exited = nil
		case <-ticker.C:
		}
	}
}

func reportDaemonStartupError(dir string, reason error) {
	if dir == "" || reason == nil {
		return
	}
	file, err := os.CreateTemp(dir, ".error-")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(reason.Error())
	if errors.Join(err, file.Close()) == nil {
		_ = os.Link(file.Name(), filepath.Join(dir, daemonStartupError))
	}
}
