package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
)

var (
	ErrStale               = errors.New("session list changed")
	ErrTerminalUnavailable = errors.New("terminal is unavailable")
)

type Client struct {
	peer      *ipc.Peer
	Welcome   ipc.Welcome
	mu        sync.Mutex
	pending   map[uint64]chan ipc.Result
	streams   map[uint64]*Stream
	state     chan model.State
	attention chan model.Attention
	next      atomic.Uint64
}

func Dial(ctx context.Context, profile ipc.Profile) (*Client, error) {
	conn, err := ipc.Dial(ctx, profile)
	if err != nil {
		return nil, err
	}
	unwatch := context.AfterFunc(ctx, func() { conn.Close() })
	welcome, err := ipc.ClientHandshake(conn, ipc.LocalHello())
	unwatch()
	if err != nil {
		conn.Close()
		return nil, err
	}
	c := &Client{
		peer: ipc.NewPeer(conn), Welcome: welcome, pending: make(map[uint64]chan ipc.Result),
		streams: make(map[uint64]*Stream), state: make(chan model.State, 1),
		attention: make(chan model.Attention, 1),
	}
	go c.read()
	return c, nil
}

func (c *Client) Close()                            { c.peer.Close() }
func (c *Client) Done() <-chan struct{}             { return c.peer.Done() }
func (c *Client) Changes() <-chan model.State       { return c.state }
func (c *Client) Attention() <-chan model.Attention { return c.attention }

func (c *Client) Call(ctx context.Context, request ipc.Control, result *ipc.Result) error {
	return c.call(ctx, c.next.Add(1), request, result)
}

func (c *Client) call(ctx context.Context, id uint64, request ipc.Control, result *ipc.Result) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f := ipc.Marshal(ipc.Request, id, 0, 0, request)
	if len(f.Payload)+64 > ipc.MaxFrame {
		return ipc.ErrFrameSize
	}
	ready := make(chan ipc.Result, 1)
	c.mu.Lock()
	c.pending[id] = ready
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	if !c.peer.Send(f) {
		return io.ErrClosedPipe
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.Done():
		return io.ErrClosedPipe
	case frame := <-ready:
		if frame.Code == "stale" {
			return fmt.Errorf("%w: %s", ErrStale, frame.Error)
		}
		if frame.Code == "terminal-unavailable" {
			return ErrTerminalUnavailable
		}
		if frame.Error != "" {
			return errors.New(frame.Error)
		}
		if result != nil {
			*result = frame
		}
		return nil
	}
}

func (c *Client) Attach(ctx context.Context, paneID string, liveOnly bool) (*Stream, error) {
	id := c.next.Add(1)
	s := &Stream{ID: id, client: c, wake: make(chan struct{}, 1), done: make(chan struct{})}
	c.mu.Lock()
	c.streams[id] = s
	c.mu.Unlock()
	if err := c.call(ctx, id, ipc.Control{Op: "attach", PaneID: paneID, StreamID: id, LiveOnly: liveOnly}, nil); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (c *Client) read() {
	defer c.Close()
	for {
		f, err := c.peer.Read()
		if err != nil {
			return
		}
		switch f.Kind {
		case ipc.Response:
			var result ipc.Result
			if ipc.Decode(f.Payload, &result) != nil {
				return
			}
			c.mu.Lock()
			ch := c.pending[f.ID]
			c.mu.Unlock()
			if ch != nil {
				ch <- result
			}
		case ipc.State:
			var state model.State
			if ipc.Decode(f.Payload, &state) != nil {
				return
			}
			select {
			case <-c.state:
			default:
			}
			c.state <- state
		case ipc.Attention:
			var state model.Attention
			if ipc.Decode(f.Payload, &state) != nil {
				return
			}
			select {
			case <-c.attention:
			default:
			}
			c.attention <- state
		case ipc.AttachStart, ipc.ReplayChunk, ipc.ReplayEnd, ipc.Output, ipc.GridResize, ipc.StreamEnd:
			c.mu.Lock()
			s := c.streams[f.Stream]
			c.mu.Unlock()
			if s != nil && !s.enqueue(f) {
				return
			}
		default:
			return
		}
	}
}
