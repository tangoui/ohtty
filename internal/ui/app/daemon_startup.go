package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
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
			return readStartupError(data)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-deadline.C:
			return i18n.NewError("system.bootTimeout")
		case err := <-exited:
			if data, readErr := os.ReadFile(status); readErr == nil {
				return readStartupError(data)
			}
			if err != nil {
				return i18n.WrapError(err, "system.bootExit", "error", err)
			}
			// A duplicate can exit because another daemon is already starting.
			exited = nil
		case <-ticker.C:
		}
	}
}

func readStartupError(data []byte) error {
	var reason i18n.ErrorVersions
	if json.Unmarshal(data, &reason) == nil && reason.Original != "" {
		return reason
	}
	return errors.New(string(data))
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
	err = json.NewEncoder(file).Encode(i18n.Versions(reason))
	if errors.Join(err, file.Close()) == nil {
		_ = os.Link(file.Name(), filepath.Join(dir, daemonStartupError))
	}
}
