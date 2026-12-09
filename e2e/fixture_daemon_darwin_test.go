package e2e

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

// The shutdown reply only acknowledges the request. Wait for the daemon to
// finish retiring its detached hosts before removing the fixture's data dir.
func reapFixtureDaemon(t *testing.T, cmd *exec.Cmd, profile ipc.Profile) <-chan struct{} {
	t.Helper()
	stopped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(stopped)
	}()
	t.Cleanup(func() {
		select {
		case <-stopped:
			return // Some fixtures intentionally crash the daemon to test recovery.
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if remote, err := client.Dial(ctx, profile); err == nil {
			_ = remote.Call(ctx, ipc.Control{Op: "shutdownAll"}, nil)
			remote.Close()
		}
		select {
		case <-stopped:
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			<-stopped
			t.Error("fixture daemon did not complete shutdown")
		}
	})
	return stopped
}
