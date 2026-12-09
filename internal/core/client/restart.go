package client

import (
	"context"
	"errors"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"io"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

// RestartDaemon reuses graceful shutdown and host reattachment. A different
// daemon must answer before the restart is reported as successful.
func RestartDaemon(ctx context.Context, profile ipc.Profile, previous *Client, launch func() error) error {
	if err := previous.Call(ctx, ipc.Control{Op: "shutdown"}, nil); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		return err
	}
	select {
	case <-previous.Done():
	case <-ctx.Done():
		return ctx.Err()
	}
	var lastLaunch time.Time
	var launchErr error
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, time.Second)
		next, err := Dial(attempt, profile)
		ready := false
		if err == nil {
			ready = next.Welcome.Instance != previous.Welcome.Instance &&
				next.Call(attempt, ipc.Control{Op: "list"}, nil) == nil
			next.Close()
		}
		cancel()
		if ready {
			return nil
		}
		if ctx.Err() == nil && time.Since(lastLaunch) >= time.Second {
			// The socket can close before the app releases its single-instance
			// claim, so a launch may exit early and need a retry.
			launchErr = launch()
			lastLaunch = time.Now()
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
	}
	cause := errors.Join(ctx.Err(), launchErr)
	return i18n.WrapError(cause, "system.restartTimeout", "error", cause)
}
