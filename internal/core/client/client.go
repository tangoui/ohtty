package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

var (
	ErrStale               = errors.New("session list changed")
	ErrTerminalUnavailable = errors.New("terminal is unavailable")
)

type Client struct {
	peer          *ipc.Peer
	Welcome       ipc.Welcome
	mu            sync.Mutex
	pending       map[uint64]*pendingResult
	streams       map[uint64]*Stream
	state         chan model.State
	attention     chan model.Attention
	git           chan map[string]uint64
	inventoryWake chan struct{}
	inventory     map[string]ipc.AgentInventoryUpdate
	next          atomic.Uint64
	localized     bool
}

func Dial(ctx context.Context, profile ipc.Profile) (*Client, error) {
	return dial(ctx, profile, false)
}

// DialWindow enables messages localized for the desktop UI.
func DialWindow(ctx context.Context, profile ipc.Profile) (*Client, error) {
	return dial(ctx, profile, true)
}

func dial(ctx context.Context, profile ipc.Profile, localized bool) (*Client, error) {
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
		peer: ipc.NewPeer(conn), Welcome: welcome, pending: make(map[uint64]*pendingResult),
		streams: make(map[uint64]*Stream), state: make(chan model.State, 1),
		attention: make(chan model.Attention, 1), git: make(chan map[string]uint64, 1),
		inventoryWake: make(chan struct{}, 1), localized: localized,
	}
	go c.read()
	return c, nil
}

func (c *Client) Close()                               { c.peer.Close() }
func (c *Client) Done() <-chan struct{}                { return c.peer.Done() }
func (c *Client) Changes() <-chan model.State          { return c.state }
func (c *Client) Attention() <-chan model.Attention    { return c.attention }
func (c *Client) GitUpdates() <-chan map[string]uint64 { return c.git }

func (c *Client) InventoryChanges() <-chan struct{} { return c.inventoryWake }

func (c *Client) TakeInventoryChanges() map[string]ipc.AgentInventoryUpdate {
	c.mu.Lock()
	defer c.mu.Unlock()
	updates := c.inventory
	c.inventory = nil
	return updates
}

func (c *Client) Call(ctx context.Context, request ipc.Control, result *ipc.Result) error {
	return c.call(ctx, c.next.Add(1), request, result, nil)
}

func (c *Client) DiscoverGit(ctx context.Context, request ipc.Control, result *ipc.Result, progress func(ipc.GitRepositoryEntry)) error {
	return c.call(ctx, c.next.Add(1), request, result, progress)
}

func (c *Client) SearchWorkspaceFiles(ctx context.Context, request ipc.Control, result *ipc.Result, progress func([]ipc.FileMatch)) error {
	return c.callWithCallbacks(ctx, c.next.Add(1), request, result, nil, nil, nil, progress)
}

func (c *Client) call(ctx context.Context, id uint64, request ipc.Control, result *ipc.Result, progress func(ipc.GitRepositoryEntry)) error {
	return c.callWithUpload(ctx, id, request, result, progress, nil)
}

func (c *Client) callWithUpload(ctx context.Context, id uint64, request ipc.Control, result *ipc.Result, progress func(ipc.GitRepositoryEntry), upload func(uint64) error) error {
	return c.callWithCallbacks(ctx, id, request, result, progress, upload, nil, nil)
}

func (c *Client) callWithCallbacks(ctx context.Context, id uint64, request ipc.Control, result *ipc.Result, progress func(ipc.GitRepositoryEntry), upload func(uint64) error, message func(ipc.GitMessageEvent), fileProgress func([]ipc.FileMatch)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	kind, limit := ipc.Request, ipc.MaxFrame
	if request.Op == "saveDocument" {
		if c.Welcome.Capabilities&ipc.FileDocumentV1 == 0 {
			return ipc.ErrProtocol
		}
		kind, limit = ipc.FileSaveRequest, ipc.MaxInspection
	}
	f := ipc.Marshal(kind, id, 0, 0, request)
	if len(f.Payload)+64 > limit {
		return ipc.ErrFrameSize
	}
	ready := &pendingResult{response: make(chan ipc.Result, 1), inspection: ipc.InspectionCapability(request.Op) != 0, progress: progress, gitMessage: message, fileProgress: fileProgress}
	c.mu.Lock()
	c.pending[id] = ready
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	send := c.peer.Send
	if kind == ipc.FileSaveRequest {
		send = c.peer.SendFileSave
	}
	if !send(f) {
		return io.ErrClosedPipe
	}
	if upload != nil {
		if err := upload(id); err != nil {
			return err
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.Done():
		return io.ErrClosedPipe
	case frame := <-ready.response:
		if c.localized && frame.ErrorEnglish != "" && i18n.Current() == i18n.English {
			frame.Error = frame.ErrorEnglish
		}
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
	if err := c.call(ctx, id, ipc.Control{Op: "attach", PaneID: paneID, StreamID: id, LiveOnly: liveOnly}, nil, nil); err != nil {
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
		case ipc.Response, ipc.InspectionData:
			c.mu.Lock()
			pending := c.pending[f.ID]
			c.mu.Unlock()
			if pending != nil && !pending.accept(f) {
				return
			}
		case ipc.GitMessageData:
			c.mu.Lock()
			pending := c.pending[f.ID]
			c.mu.Unlock()
			if pending != nil && pending.gitMessage != nil {
				var event ipc.GitMessageEvent
				if ipc.Decode(f.Payload, &event) != nil {
					return
				}
				pending.gitMessage(event)
			}
		case ipc.GitDiscoveryProgress:
			c.mu.Lock()
			pending := c.pending[f.ID]
			c.mu.Unlock()
			if pending != nil && pending.progress != nil {
				var entry ipc.GitRepositoryEntry
				if ipc.Decode(f.Payload, &entry) == nil {
					pending.progress(entry)
				}
			}
		case ipc.FileSearchProgress:
			c.mu.Lock()
			pending := c.pending[f.ID]
			c.mu.Unlock()
			if pending != nil && pending.fileProgress != nil {
				var batch []ipc.FileMatch
				if ipc.Decode(f.Payload, &batch) == nil {
					pending.fileProgress(batch)
				}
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
		case ipc.GitUpdates:
			if c.Welcome.Capabilities&ipc.GitV1 == 0 {
				return
			}
			var versions map[string]uint64
			if ipc.Decode(f.Payload, &versions) != nil {
				return
			}
			select {
			case <-c.git:
			default:
			}
			c.git <- versions
		case ipc.AgentInventoryChanged:
			var update ipc.AgentInventoryUpdate
			if c.Welcome.Capabilities&ipc.AgentInventoryV1 == 0 || ipc.Decode(f.Payload, &update) != nil {
				return
			}
			c.mu.Lock()
			if c.inventory == nil {
				c.inventory = make(map[string]ipc.AgentInventoryUpdate)
			}
			if update.Revision > c.inventory[update.Host].Revision {
				c.inventory[update.Host] = update
			}
			c.mu.Unlock()
			select {
			case c.inventoryWake <- struct{}{}:
			default:
			}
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
