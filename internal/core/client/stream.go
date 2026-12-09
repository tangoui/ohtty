package client

import (
	"context"
	"io"
	"sync"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

type Stream struct {
	ID                 uint64
	client             *Client
	mu                 sync.Mutex
	queue              []ipc.Frame
	bytes              int
	wake, done         chan struct{}
	closeOnce          sync.Once
	started, replaying bool
	sequence           uint64
}

func (s *Stream) Next(ctx context.Context) (ipc.Frame, error) {
	for {
		s.mu.Lock()
		if len(s.queue) != 0 {
			f := s.queue[0]
			s.queue[0] = ipc.Frame{}
			s.queue = s.queue[1:]
			s.bytes -= len(f.Payload) + 64
			err := s.accept(f)
			s.mu.Unlock()
			return f, err
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ipc.Frame{}, ctx.Err()
		case <-s.done:
			return ipc.Frame{}, io.ErrClosedPipe
		case <-s.client.Done():
			return ipc.Frame{}, io.ErrClosedPipe
		case <-s.wake:
		}
	}
}

func (s *Stream) accept(f ipc.Frame) error {
	if !s.started {
		var start ipc.Start
		if f.Kind != ipc.AttachStart || ipc.Decode(f.Payload, &start) != nil || !start.Grid.Valid() {
			return ipc.ErrProtocol
		}
		s.started, s.replaying, s.sequence = true, start.Replay, f.Sequence
		return nil
	}
	if s.replaying {
		if f.Sequence != s.sequence || (f.Kind != ipc.ReplayChunk && f.Kind != ipc.ReplayEnd) {
			return ipc.ErrProtocol
		}
		s.replaying = f.Kind != ipc.ReplayEnd
		return nil
	}
	if f.Kind != ipc.Output && f.Kind != ipc.GridResize && f.Kind != ipc.StreamEnd {
		return ipc.ErrProtocol
	}
	if f.Sequence != s.sequence+1 {
		return ipc.ErrProtocol
	}
	s.sequence = f.Sequence
	return nil
}

func (s *Stream) enqueue(f ipc.Frame) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return true
	default:
	}
	s.bytes += len(f.Payload) + 64
	if s.bytes > ipc.MaxReplay+(4<<20) {
		return false
	}
	s.queue = append(s.queue, f)
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return true
}

func (s *Stream) Write(b []byte) (int, error) {
	select {
	case <-s.done:
		return 0, io.ErrClosedPipe
	default:
	}
	total := 0
	for len(b) > 0 {
		n := min(len(b), 64<<10)
		if !s.client.peer.Send(ipc.Frame{Kind: ipc.Input, Stream: s.ID, Payload: append([]byte(nil), b[:n]...)}) {
			return total, io.ErrClosedPipe
		}
		total += n
		b = b[n:]
	}
	return total, nil
}

func (s *Stream) report(op string, g ipc.Grid) error {
	select {
	case <-s.done:
		return io.ErrClosedPipe
	default:
	}
	id := s.client.next.Add(1)
	f := ipc.Marshal(ipc.Request, id, 0, 0, ipc.Control{Op: op, StreamID: s.ID, Grid: g})
	if !s.client.peer.Send(f) {
		return io.ErrClosedPipe
	}
	return nil
}

func (s *Stream) Request(ctx context.Context, op string, g ipc.Grid) error {
	return s.client.Call(ctx, ipc.Control{Op: op, StreamID: s.ID, Grid: g}, nil)
}

func (s *Stream) Resize(g ipc.Grid) error { return s.report("viewport", g) }
func (s *Stream) Focus() error            { return s.report("focus", ipc.Grid{}) }

func (s *Stream) ReportAttentionFocus(active, preserveUnread bool) {
	if s.client.Welcome.Capabilities&ipc.AttentionV1 == 0 {
		return
	}
	s.client.peer.Send(ipc.Marshal(ipc.Request, s.client.next.Add(1), 0, 0, ipc.Control{Op: "attentionFocus", StreamID: s.ID, Active: active, PreserveUnread: preserveUnread}))
}

func (s *Stream) Close() error {
	s.closeOnce.Do(func() {
		_ = s.report("detach", ipc.Grid{})
		s.mu.Lock()
		close(s.done)
		s.queue = nil
		s.mu.Unlock()
		s.client.mu.Lock()
		delete(s.client.streams, s.ID)
		s.client.mu.Unlock()
	})
	return nil
}
