package codex

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"golang.org/x/net/websocket"
)

type sharedServer struct {
	socket *websocket.Conn
	done   chan struct{}
	write  sync.Mutex
}

func connectSharedServer(ctx context.Context, request agent.StartRequest) (*sharedServer, error) {
	home := os.Getenv("CODEX_HOME")
	for _, env := range request.Env {
		if path, ok := strings.CutPrefix(env, "CODEX_HOME="); ok {
			home = path
		}
	}
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		home = filepath.Join(home, ".codex")
	}
	path, err := filepath.EvalSymlinks(filepath.Join(home, "app-server-control", "app-server-control.sock"))
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("Codex control endpoint is not a Unix socket")
	}
	config, err := websocket.NewConfig("ws://localhost/", "http://localhost")
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	socket, err := websocket.NewClient(config, conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	socket.MaxPayloadBytes = 32 << 20
	server := &sharedServer{socket: socket, done: make(chan struct{})}
	go func() {
		select {
		case <-ctx.Done():
			_ = socket.SetDeadline(time.Now())
			_ = socket.Close()
		case <-server.done:
		}
	}()
	return server, nil
}

func (s *sharedServer) PID() int              { return os.Getpid() }
func (s *sharedServer) Done() <-chan struct{} { return s.done }

func (s *sharedServer) Write(value any) error {
	s.write.Lock()
	defer s.write.Unlock()
	_ = s.socket.SetWriteDeadline(time.Now().Add(2 * time.Second))
	return websocket.JSON.Send(s.socket, value)
}

func (s *sharedServer) Read(visit func(json.RawMessage)) {
	defer close(s.done)
	defer s.socket.Close()
	for {
		var frame json.RawMessage
		if err := websocket.JSON.Receive(s.socket, &frame); err != nil {
			return
		}
		visit(frame)
	}
}

func (s *sharedServer) Release(ctx context.Context) error {
	_ = s.socket.SetDeadline(time.Now())
	_ = s.socket.Close()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
