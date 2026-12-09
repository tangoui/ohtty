package window

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

// paneSource owns IPC attachments for one view. It can reconnect without
// changing the view or moving the terminal's retained UI state.
type paneSource struct {
	ctx    context.Context
	cancel context.CancelFunc
	paneID string

	mu               sync.Mutex
	client           *client.Client
	active           paneStream
	changed          chan struct{}
	liveOnly         bool
	focused          bool
	preserveUnread   bool
	grid             ipc.Grid
	sentGrid         ipc.Grid
	resizeTimer      *time.Timer
	resizeGeneration uint64
}

type paneStream interface {
	Next(context.Context) (ipc.Frame, error)
	Close() error
	Write([]byte) (int, error)
	Resize(ipc.Grid) error
	Focus() error
	ReportAttentionFocus(active, preserveUnread bool)
}

const terminalResizeQuietPeriod = 80 * time.Millisecond

func newPaneSource(ctx context.Context, id string) *paneSource {
	ctx, cancel := context.WithCancel(ctx)
	return &paneSource{ctx: ctx, cancel: cancel, paneID: id, changed: make(chan struct{})}
}

func (s *paneSource) setClient(c *client.Client) {
	s.mu.Lock()
	if s.client == c {
		s.mu.Unlock()
		return
	}
	s.client = c
	s.liveOnly = false
	old := s.active
	s.active = nil
	s.stopResizeLocked()
	s.sentGrid = ipc.Grid{}
	s.wakeLocked()
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (s *paneSource) wakeLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *paneSource) retryLive() {
	s.mu.Lock()
	s.liveOnly = true
	old := s.active
	s.active = nil
	s.stopResizeLocked()
	s.sentGrid = ipc.Grid{}
	s.wakeLocked()
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (s *paneSource) Resize(cols, rows, width, height int) error {
	g := ipc.Grid{Cols: min(cols, 400), Rows: min(rows, 200), Width: min(width, 65535), Height: min(height, 65535)}
	if !g.Valid() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grid == g || s.ctx.Err() != nil {
		return nil
	}
	s.grid = g
	if s.active == nil {
		return nil
	}
	s.stopResizeLocked()
	if s.sentGrid == g {
		return nil
	}
	generation := s.resizeGeneration
	s.resizeTimer = time.AfterFunc(terminalResizeQuietPeriod, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.resizeGeneration == generation {
			s.resizeTimer = nil
			s.sendResizeLocked()
		}
	})
	return nil
}

func (s *paneSource) stopResizeLocked() {
	s.resizeGeneration++
	if s.resizeTimer != nil {
		s.resizeTimer.Stop()
		s.resizeTimer = nil
	}
}

func (s *paneSource) sendResizeLocked() {
	if s.active != nil && s.ctx.Err() == nil && s.grid.Valid() && s.sentGrid != s.grid {
		if s.active.Resize(s.grid) == nil {
			s.sentGrid = s.grid
		}
	}
}

func (s *paneSource) flushResize() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopResizeLocked()
	s.sendResizeLocked()
}

func (s *paneSource) setFocused(focused, preserveUnread bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.focused == focused && s.preserveUnread == preserveUnread {
		return
	}
	s.focused, s.preserveUnread = focused, preserveUnread
	if s.active != nil {
		s.active.ReportAttentionFocus(focused, preserveUnread)
	}
	if focused && s.active != nil {
		_ = s.active.Focus()
	}
}

func (s *paneSource) Write(data []byte) (int, error) {
	s.mu.Lock()
	stream := s.active
	s.mu.Unlock()
	if stream == nil {
		return 0, io.ErrClosedPipe
	}
	return stream.Write(data)
}

func (s *paneSource) Close() error {
	s.cancel()
	s.setClient(nil)
	return nil
}

func (s *paneSource) next() (ipc.Frame, error) {
	for s.ctx.Err() == nil {
		s.mu.Lock()
		remote, stream, live, changed := s.client, s.active, s.liveOnly, s.changed
		s.mu.Unlock()
		if remote == nil {
			select {
			case <-changed:
				continue
			case <-s.ctx.Done():
				return ipc.Frame{}, io.EOF
			}
		}
		if stream == nil {
			s.attach(remote, live, changed)
			continue
		}
		f, err := stream.Next(s.ctx)
		s.mu.Lock()
		matches := s.active == stream
		if matches && (err != nil || f.Kind == ipc.StreamEnd) {
			s.active = nil
			s.stopResizeLocked()
			s.sentGrid = ipc.Grid{}
			if errors.Is(err, ipc.ErrProtocol) {
				s.liveOnly = true
			}
		}
		s.mu.Unlock()
		if !matches {
			continue
		}
		if err == nil && f.Kind != ipc.StreamEnd {
			return f, nil
		}
		stream.Close()
		if err != nil && remoteClosed(remote) {
			select {
			case <-changed:
			case <-s.ctx.Done():
			}
		}
	}
	return ipc.Frame{}, io.EOF
}

func remoteClosed(remote *client.Client) bool {
	select {
	case <-remote.Done():
		return true
	default:
		return false
	}
}

func (s *paneSource) attach(remote *client.Client, live bool, changed <-chan struct{}) {
	ctx, cancel := context.WithTimeout(s.ctx, 4*time.Second)
	stream, err := remote.Attach(ctx, s.paneID, live)
	cancel()
	if errors.Is(err, client.ErrTerminalUnavailable) {
		select {
		case <-s.ctx.Done():
		case <-changed:
		}
		return
	}
	if err != nil {
		timer := time.NewTimer(200 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-s.ctx.Done():
		case <-changed:
		case <-timer.C:
		}
		return
	}
	s.mu.Lock()
	if s.ctx.Err() != nil || s.changed != changed {
		s.mu.Unlock()
		stream.Close()
		return
	}
	s.active = stream
	s.sendResizeLocked()
	if s.focused {
		_ = stream.Focus()
		stream.ReportAttentionFocus(true, s.preserveUnread)
	}
	s.mu.Unlock()
}
