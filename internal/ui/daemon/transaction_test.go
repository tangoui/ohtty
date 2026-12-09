//go:build darwin || linux

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/tango/sys/pty"
)

func TestCreateRollsBackPTYOnSaveError(t *testing.T) {
	root, err := os.MkdirTemp("", "oh-tx-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := ipc.Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	path := filepath.Join(root, "state.json")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan *pty.PTY, 1)
	d, err := Open(db, func(o pty.Options) (Process, error) {
		p, err := pty.Start(o)
		if err == nil {
			started <- p
		}
		return p, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	go d.Serve(listener)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	defer d.Shutdown(ctx)
	remote, err := client.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	command := model.Command{Kind: model.Custom, Text: "exec /bin/sleep 30"}
	if err := remote.Call(ctx, ipc.Control{Op: "create", Dir: root, Command: command}, nil); err == nil {
		t.Fatal("session succeeded despite failed state replacement")
	}
	if len(d.State().Sessions) != 0 {
		t.Fatal("failed session remained visible")
	}
	select {
	case process := <-started:
		stopped := make(chan struct{})
		go func() { _, _ = process.Wait(); close(stopped) }()
		select {
		case <-stopped:
		case <-ctx.Done():
			_ = process.Signal(os.Kill)
			t.Fatal("PTY leaked after commit failure")
		}
	case <-ctx.Done():
		t.Fatal("fixture did not start a PTY")
	}
}
