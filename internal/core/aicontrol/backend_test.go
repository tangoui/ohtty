package aicontrol

import (
	"context"
	"errors"
	"io"

	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestConnectionRecoversToolsAfterDaemonRestart(t *testing.T) {
	root, err := os.MkdirTemp("", "ai-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	profile, err := ipc.NewProfile(filepath.Join(root, "p"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	start := func(instance string) (net.Listener, <-chan net.Conn) {
		t.Helper()
		listener, err := ipc.Listen(profile)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		accepted := make(chan net.Conn, 1)
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- conn
			defer conn.Close()
			if _, err := ipc.ServerHandshake(conn, instance); err != nil {
				return
			}
			for {
				frame, err := ipc.ReadFrame(conn, ipc.MaxFrame)
				if err != nil {
					return
				}
				reply := ipc.AIResult{Data: []byte(`"` + instance + `"`)}
				if err := ipc.WriteFrame(conn, ipc.Marshal(ipc.AIResponse, frame.ID, 0, 0, reply)); err != nil {
					return
				}
			}
		}()
		return listener, accepted
	}

	listener, accepted := start("old")
	conn, err := Dial(ctx, profile, ipc.AIHint{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	old := <-accepted
	call := ipc.AICall{Method: "tool", Tool: "list_sessions"}
	if result, err := conn.Call(ctx, call); err != nil || string(result.Data) != `"old"` {
		t.Fatalf("initial result: %+v, %v", result, err)
	}
	_ = listener.Close()
	_ = old.Close()
	start("new")
	if result, err := conn.Call(ctx, call); err != nil || string(result.Data) != `"new"` {
		t.Fatalf("result after restart: %+v, %v", result, err)
	}
}

func TestServeStdioFinishesWhenReconnectFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	reader, writer := io.Pipe()
	defer writer.Close()
	backend := failedBackend{done: make(chan struct{})}
	close(backend.done)
	if err := ServeStdio(ctx, reader, io.Discard, backend); !errors.Is(err, errFixtureUnavailable) {
		t.Fatalf("backend failure: %v", err)
	}
}

var errFixtureUnavailable = errors.New("fixture daemon unavailable")

type failedBackend struct {
	testBackend
	done chan struct{}
}

func (b failedBackend) Done() <-chan struct{} { return b.done }
func (b failedBackend) Err() error            { return errFixtureUnavailable }
