//go:build !darwin

package update

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/service/updater"
)

func systemIdle() time.Duration { return 0 }
func OnWake(func()) func()      { return func() {} }
func discardStage(string)       {}

func downloadBundle(context.Context, *updater.Updater, *updater.Release, string) (string, error) {
	return "", updater.ErrUnsupported
}

func beginInstall(context.Context, string, string, string, string, ipc.Profile) error {
	return updater.ErrUnsupported
}

func RunInstaller([]string) error          { return updater.ErrUnsupported }
func MarkWindowReady(string, string) error { return updater.ErrUnsupported }
