//go:build darwin || linux

package daemon_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func start(t *testing.T, profile ipc.Profile) *daemon.Daemon {
	t.Helper()
	ln, err := ipc.Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(profile.Root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := daemon.Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	go d.Serve(ln)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := d.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	return d
}

func TestReconnectRestoresPTY(t *testing.T) {
	root, err := os.MkdirTemp("", "oh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	d := start(t, profile)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	first, err := client.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	var created ipc.Result
	command := model.Command{Kind: model.Custom, Text: "stty -echo; printf '\\033[32mready\\033[0m\\n'; while IFS= read -r line; do printf 'got:%s\\n' \"$line\"; done"}
	if err := first.Call(ctx, ipc.Control{Op: "create", Dir: root, Command: command}, &created); err != nil {
		t.Fatal(err)
	}
	stream, err := first.Attach(ctx, created.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	emulator := replay(t, ctx, stream)
	waitText(t, ctx, stream, emulator, "ready")
	first.Close()

	second, err := client.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	stream, err = second.Attach(ctx, created.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	reconnected := replay(t, ctx, stream)
	if got, want := reconnected.Snapshot(), emulator.Snapshot(); !reflect.DeepEqual(got.Rows, want.Rows) {
		t.Fatalf("reconnected screen differs:\n%s\n%s", screenText(reconnected), screenText(emulator))
	}
	if _, err := stream.Write([]byte("running\n")); err != nil {
		t.Fatal(err)
	}
	waitText(t, ctx, stream, reconnected, "got:running")

	other, err := client.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	for _, size := range []ipc.Grid{{Cols: 84, Rows: 25}, {Cols: 90, Rows: 28}} {
		ref := other
		if size.Cols == 84 {
			ref = second
		}
		var result ipc.Result
		op := ipc.Control{Op: "viewport", StreamID: stream.ID, Grid: size}
		if ref == other {
			observer, err := other.Attach(ctx, created.PaneID, true)
			if err != nil {
				t.Fatal(err)
			}
			startFrame, err := observer.Next(ctx)
			if err != nil || startFrame.Kind != ipc.AttachStart {
				t.Fatalf("fallback: %v %v", startFrame, err)
			}
			op.StreamID = observer.ID
			defer observer.Close()
		}
		if err := ref.Call(ctx, op, &result); err != nil {
			t.Fatal(err)
		}
		if ref == second {
			op.Op = "focus"
			if err := ref.Call(ctx, op, &result); err != nil {
				t.Fatal(err)
			}
		}
	}
	resized, err := stream.Next(ctx)
	var grid ipc.Grid
	if err != nil || resized.Kind != ipc.GridResize || ipc.Decode(resized.Payload, &grid) != nil || grid.Cols != 84 {
		t.Fatalf("focused viewport: %+v, %v, %v", grid, resized.Kind, err)
	}
	lateObserver, err := other.Attach(ctx, created.PaneID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lateObserver.Close()
	frame, err := lateObserver.Next(ctx)
	var info ipc.Start
	if err != nil || ipc.Decode(frame.Payload, &info) != nil || info.Replay || info.Grid.Cols != 84 {
		t.Fatalf("non-owner viewport changed shared grid: %+v, %v", info, err)
	}
	var state ipc.Result
	if err := second.Call(ctx, ipc.Control{Op: "list"}, &state); err != nil {
		t.Fatal(err)
	}
	stale := state.State.Revision - 1
	if err := second.Call(ctx, ipc.Control{Op: "closePane", SessionID: created.SessionID, PaneID: created.PaneID, Revision: &stale}, &ipc.Result{}); !errors.Is(err, client.ErrStale) {
		t.Fatalf("stale update: %v", err)
	}

	if err := d.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	start(t, profile)
	restored, err := client.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if err := restored.Call(ctx, ipc.Control{Op: "list"}, &state); err != nil {
		t.Fatal(err)
	}
	pane := state.State.Sessions[0].Panes[0]
	if pane.Status != model.Interrupted || pane.LastCommand != command.Text {
		t.Fatalf("restored %+v", pane)
	}
}

func TestTerminalReplyWithoutWindow(t *testing.T) {
	root, err := os.MkdirTemp("", "oh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	profile, _ := ipc.NewProfile(root)
	start(t, profile)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := client.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	command := model.Command{Kind: model.Custom, Text: `stty raw -echo; printf '\033[6n'; dd bs=1 count=6 of=result 2>/dev/null`}
	if err := c.Call(ctx, ipc.Control{Op: "create", Dir: root, Command: command}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.Changes():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for {
		if b, _ := os.ReadFile(filepath.Join(root, "result")); string(b) == "\x1b[1;1R" {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("daemon did not answer a terminal query without a window attached")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func replay(t *testing.T, ctx context.Context, stream *client.Stream) *vt.Terminal {
	t.Helper()
	f, err := stream.Next(ctx)
	if err != nil || f.Kind != ipc.AttachStart {
		t.Fatalf("attach: %+v %v", f, err)
	}
	var start ipc.Start
	if err := ipc.Decode(f.Payload, &start); err != nil {
		t.Fatal(err)
	}
	var ready bool
	emulator := vt.NewReplayTarget(vt.Options{Cols: start.Grid.Cols, Rows: start.Grid.Rows}, func(err error) {
		if err != nil {
			t.Error(err)
		}
		ready = err == nil
	})
	for {
		f, err = stream.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		switch f.Kind {
		case ipc.ReplayChunk:
			emulator.Write(f.Payload)
		case ipc.ReplayEnd:
			if !ready {
				t.Fatal("no replay installed")
			}
			return emulator
		default:
			t.Fatalf("received frame type %d during replay", f.Kind)
		}
	}
}

func waitText(t *testing.T, ctx context.Context, stream *client.Stream, terminal *vt.Terminal, want string) {
	t.Helper()
	for !strings.Contains(screenText(terminal), want) {
		f, err := stream.Next(ctx)
		if err != nil {
			t.Fatalf("receive %q: %v, screen %q", want, err, screenText(terminal))
		}
		if f.Kind == ipc.Output {
			terminal.Write(f.Payload)
		}
	}
}

func screenText(terminal *vt.Terminal) string {
	var out strings.Builder
	for _, row := range terminal.Snapshot().Rows {
		for _, cell := range row.Cells {
			if cell.Rune == 0 {
				out.WriteByte(' ')
			} else {
				out.WriteRune(cell.Rune)
			}
		}
		out.WriteByte('\n')
	}
	return out.String()
}

var _ io.Writer = (*client.Stream)(nil)
