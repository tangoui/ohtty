package aicontrol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

type Backend interface {
	Call(context.Context, ipc.AICall) (ipc.AIResult, error)
	Updates() <-chan ipc.AIUpdate
}

type peerConnection struct {
	peer    *ipc.Peer
	mu      sync.Mutex
	pending map[uint64]chan ipc.AIResult
	updates chan ipc.AIUpdate
	next    atomic.Uint64
}

func dialPeer(ctx context.Context, profile ipc.Profile, hint ipc.AIHint) (*peerConnection, error) {
	conn, err := ipc.Dial(ctx, profile)
	if err != nil {
		return nil, err
	}
	unwatch := context.AfterFunc(ctx, func() { conn.Close() })
	welcome, err := ipc.ClientHandshake(conn, ipc.AIHello(hint))
	unwatch()
	if err != nil {
		conn.Close()
		return nil, err
	}
	if welcome.Capabilities&ipc.AIControlV1 == 0 {
		conn.Close()
		return nil, errAIUnsupported
	}
	c := &peerConnection{peer: ipc.NewPeer(conn), pending: make(map[uint64]chan ipc.AIResult), updates: make(chan ipc.AIUpdate, 128)}
	go c.read()
	return c, nil
}

func (c *peerConnection) Close() { c.peer.Close() }

func (c *peerConnection) Call(ctx context.Context, call ipc.AICall) (ipc.AIResult, error) {
	if err := ctx.Err(); err != nil {
		return ipc.AIResult{}, err
	}
	id := c.next.Add(1)
	f := ipc.Marshal(ipc.AIRequest, id, 0, 0, call)
	if len(f.Payload) > ipc.MaxFrame-64 {
		return ipc.AIResult{}, ipc.ErrFrameSize
	}
	reply := make(chan ipc.AIResult, 1)
	c.mu.Lock()
	c.pending[id] = reply
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	if !c.peer.Send(f) {
		return ipc.AIResult{}, io.ErrClosedPipe
	}
	select {
	case <-ctx.Done():
		c.peer.Send(ipc.Marshal(ipc.AIRequest, 0, 0, 0, ipc.AICall{Method: "cancel", Cancel: id}))
		return ipc.AIResult{}, ctx.Err()
	case <-c.peer.Done():
		return ipc.AIResult{}, io.ErrClosedPipe
	case result := <-reply:
		return result, nil
	}
}

func (c *peerConnection) read() {
	defer close(c.updates)
	defer c.Close()
	for {
		f, err := c.peer.Read()
		if err != nil {
			return
		}
		switch f.Kind {
		case ipc.AIResponse:
			var result ipc.AIResult
			if ipc.Decode(f.Payload, &result) != nil {
				return
			}
			c.mu.Lock()
			reply := c.pending[f.ID]
			delete(c.pending, f.ID)
			c.mu.Unlock()
			if reply != nil {
				reply <- result
			}
		case ipc.AIResourceUpdate:
			var update ipc.AIUpdate
			if ipc.Decode(f.Payload, &update) != nil {
				return
			}
			select {
			case c.updates <- update:
			default:
			}
		default:
			return
		}
	}
}

var errAIUnsupported = i18n.NewError("aiControl.upgradeRequired")

// Connection maintains one client-facing session across daemon restarts.
type Connection struct {
	mu            sync.Mutex
	active        *peerConnection
	changed       chan struct{}
	updates       chan ipc.AIUpdate
	done          chan struct{}
	cancel        context.CancelFunc
	err           error
	subscriptions map[string]struct{}
	watchList     bool
}

func Dial(ctx context.Context, profile ipc.Profile, hint ipc.AIHint) (*Connection, error) {
	peer, err := dialWithBackoff(ctx, profile, hint)
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	c := &Connection{active: peer, changed: make(chan struct{}), updates: make(chan ipc.AIUpdate, 128),
		done: make(chan struct{}), cancel: cancel, subscriptions: make(map[string]struct{})}
	go c.run(lifetime, profile, hint, peer)
	return c, nil
}

func dialWithBackoff(ctx context.Context, profile ipc.Profile, hint ipc.AIHint) (*peerConnection, error) {
	delay := 50 * time.Millisecond
	var lastErr error
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, time.Second)
		peer, err := dialPeer(attempt, profile, hint)
		cancel()
		if err == nil || errors.Is(err, errAIUnsupported) {
			return peer, err
		}
		lastErr = err
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		delay = min(2*delay, 500*time.Millisecond)
	}
	return nil, errors.Join(ctx.Err(), lastErr)
}

func (c *Connection) Close() {
	c.cancel()
	<-c.done
}

func (c *Connection) Updates() <-chan ipc.AIUpdate { return c.updates }
func (c *Connection) Done() <-chan struct{}        { return c.done }

func (c *Connection) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Connection) signalLocked() {
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *Connection) run(ctx context.Context, profile ipc.Profile, hint ipc.AIHint, peer *peerConnection) {
	defer close(c.done)
	defer close(c.updates)
	for {
		select {
		case <-ctx.Done():
			peer.Close()
			return
		case update, ok := <-peer.updates:
			if ok {
				c.publish(update)
				continue
			}
		}
		c.mu.Lock()
		c.active = nil
		c.signalLocked()
		uris := make([]string, 0, len(c.subscriptions))
		for uri := range c.subscriptions {
			uris = append(uris, uri)
		}
		watchList := c.watchList
		c.mu.Unlock()

		retry, cancel := context.WithTimeout(ctx, 5*time.Second)
		next, err := dialWithBackoff(retry, profile, hint)
		if err == nil {
			err = c.restoreSubscriptions(retry, next, uris, watchList)
		}
		cancel()
		if err != nil {
			if next != nil {
				next.Close()
			}
			if ctx.Err() == nil {
				c.mu.Lock()
				c.err = fmt.Errorf("reconnect to ohtty daemon: %w", err)
				c.mu.Unlock()
			}
			return
		}
		peer = next
		c.mu.Lock()
		c.active = peer
		c.signalLocked()
		c.mu.Unlock()
	}
}

func (c *Connection) restoreSubscriptions(ctx context.Context, peer *peerConnection, uris []string, watchList bool) error {
	if watchList {
		result, err := peer.Call(ctx, ipc.AICall{Method: "resources"})
		if err != nil {
			return err
		}
		if result.Code == "" {
			c.publish(ipc.AIUpdate{ListChanged: true})
		}
	}
	for _, uri := range uris {
		result, err := peer.Call(ctx, ipc.AICall{Method: "subscribe", URI: uri})
		if err != nil {
			return err
		}
		if result.Code == "" {
			c.publish(ipc.AIUpdate{URI: uri})
		} else {
			c.mu.Lock()
			delete(c.subscriptions, uri)
			c.mu.Unlock()
		}
	}
	return nil
}

func (c *Connection) publish(update ipc.AIUpdate) {
	select {
	case c.updates <- update:
	default:
	}
}

func (c *Connection) Call(ctx context.Context, call ipc.AICall) (ipc.AIResult, error) {
	var failed *peerConnection
	for {
		if err := ctx.Err(); err != nil {
			return ipc.AIResult{}, err
		}
		c.mu.Lock()
		peer, changed := c.active, c.changed
		c.mu.Unlock()
		if peer == nil || peer == failed {
			select {
			case <-c.done:
				if err := c.Err(); err != nil {
					return ipc.AIResult{}, err
				}
				return ipc.AIResult{}, io.ErrClosedPipe
			case <-ctx.Done():
				return ipc.AIResult{}, ctx.Err()
			case <-changed:
				continue
			}
		}
		select {
		case <-peer.peer.Done():
			failed = peer
			continue
		default:
		}
		result, err := peer.Call(ctx, call)
		if errors.Is(err, io.ErrClosedPipe) {
			if retryableCall(call) {
				failed = peer
				continue
			}
			// A disconnected daemon may already have applied the action.
			return result, fmt.Errorf("daemon disconnected while handling the call: %w", err)
		}
		if err == nil {
			c.mu.Lock()
			if result.Code == "disabled" {
				clear(c.subscriptions)
				c.watchList = false
			} else if result.Code == "" {
				switch call.Method {
				case "subscribe":
					c.subscriptions[call.URI] = struct{}{}
				case "unsubscribe":
					delete(c.subscriptions, call.URI)
				case "resources":
					c.watchList = true
				}
			}
			c.mu.Unlock()
		}
		return result, err
	}
}

func retryableCall(call ipc.AICall) bool {
	switch call.Method {
	case "status", "resources", "read", "subscribe", "unsubscribe":
		return true
	case "tool":
		switch call.Tool {
		case "list_sessions", "read_terminal", "get_attention", "git_status", "wait_for":
			return true
		}
	}
	return false
}
