package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

// ExportLegacyHistory takes read-only views of live panes before the one-time
// upgrade from a daemon that owns its PTYs. It does not focus or resize them.
func ExportLegacyHistory(ctx context.Context, profile ipc.Profile) (int, error) {
	remote, err := client.Dial(ctx, profile)
	if err != nil {
		return 0, err
	}
	defer remote.Close()
	var result ipc.Result
	if err := remote.Call(ctx, ipc.Control{Op: "list"}, &result); err != nil {
		return 0, err
	}
	if result.State == nil {
		return 0, ipc.ErrProtocol
	}
	settings := result.State.Settings
	if settings.DisableHistory {
		return 0, nil
	}
	count := 0
	for _, session := range result.State.Sessions {
		for _, pane := range session.AllPanes() {
			if pane.Status != model.Running {
				continue
			}
			err := exportPaneHistory(ctx, profile, remote, pane.ID, settings.HistoryEpoch)
			if err != nil {
				return count, err
			}
			count++
		}
	}
	return count, nil
}

func exportPaneHistory(ctx context.Context, profile ipc.Profile, remote *client.Client, pane string, epoch uint64) error {
	ctx, finish := context.WithTimeout(ctx, 5*time.Second)
	defer finish()
	stream, err := remote.Attach(ctx, pane, false)
	if err != nil {
		return err
	}
	defer stream.Close()
	first, err := stream.Next(ctx)
	var start ipc.Start
	if err != nil || ipc.Decode(first.Payload, &start) != nil || !start.Replay {
		return errors.New("legacy terminal has no replay snapshot")
	}
	history := historyFrame{Version: 1, Grid: start.Grid, Epoch: epoch, Time: time.Now()}
	for {
		part, err := stream.Next(ctx)
		if err != nil {
			return err
		}
		if part.Kind == ipc.ReplayEnd {
			break
		}
		history.Data = append(history.Data, part.Payload...)
	}
	unlock, err := lockHostFile(filepath.Join(profile.Root, "history.lock"), true)
	if err != nil {
		return err
	}
	defer unlock()
	policy, err := loadPolicy(profile)
	if err != nil {
		return err
	}
	if policy.Disabled || policy.Epoch != epoch {
		return os.ErrPermission
	}
	return writeHistory(profile, pane, history)
}
