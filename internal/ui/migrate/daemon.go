package migrate

import (
	"context"
	"errors"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func StopLegacyDaemon(profile ipc.Profile) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	remote, err := client.Dial(ctx, profile)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return nil
	}
	if err != nil {
		return i18n.WrapError(err, "system.connectLegacy", "error", err)
	}
	defer remote.Close()
	if err := remote.Call(ctx, ipc.Control{Op: "shutdown"}, nil); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		return i18n.WrapError(err, "system.quitLegacy", "error", err)
	}
	select {
	case <-remote.Done():
	case <-ctx.Done():
		return i18n.WrapError(ctx.Err(), "system.waitLegacy", "error", ctx.Err())
	}
	for ctx.Err() == nil {
		conn, err := ipc.Dial(ctx, profile)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return nil
		}
		if err != nil {
			return i18n.WrapError(err, "system.waitLegacyListener", "error", err)
		}
		conn.Close()
		time.Sleep(40 * time.Millisecond)
	}
	return i18n.WrapError(ctx.Err(), "system.waitLegacyListener", "error", ctx.Err())
}

func WaitDaemon(profile ipc.Profile) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		remote, err := client.Dial(attempt, profile)
		if err == nil {
			err = remote.Call(attempt, ipc.Control{Op: "list"}, nil)
			remote.Close()
		}
		cancel()
		if err == nil {
			return nil
		}
		time.Sleep(75 * time.Millisecond)
	}
	return i18n.WrapError(ctx.Err(), "system.waitCurrent", "error", ctx.Err())
}
