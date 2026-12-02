package ipc

import (
	"context"
	"io"
	"net"
	"sync"
	"time"
)

type writeBatch struct {
	frames  []Frame
	bytes   int
	replay  bool
	written chan struct{}
}

// Peer serializes writes without holding application locks during I/O.
type Peer struct {
	conn               net.Conn
	mu                 sync.Mutex
	queue              []writeBatch
	bytes, replayBytes int
	wake               chan struct{}
	done               chan struct{}
	once               sync.Once
}

func NewPeer(conn net.Conn) *Peer {
	p := &Peer{conn: conn, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go p.write()
	return p
}

func (p *Peer) Done() <-chan struct{} { return p.done }

func (p *Peer) Close() {
	p.once.Do(func() {
		p.mu.Lock()
		close(p.done)
		p.queue = nil
		p.mu.Unlock()
		_ = p.conn.Close()
	})
}

func (p *Peer) Read() (Frame, error) { return ReadFrame(p.conn, MaxFrame) }

func (p *Peer) ReadFileRequest() (Frame, error) { return readFileSaveFrame(p.conn) }

func (p *Peer) Send(f Frame) bool { return p.enqueue([]Frame{f}, false) }

// SendInspection sends one bounded, contiguous response over an inspection connection.
func (p *Peer) SendInspection(frames []Frame) bool { return p.enqueue(frames, len(frames) > 1) }

func (p *Peer) SendFileSave(f Frame) bool { return p.enqueue([]Frame{f}, true) }

// SendReplay queues a contiguous prelude without charging its size to the
// incremental output queue. It also keeps trailing output behind the replay.
func (p *Peer) SendReplay(frames []Frame) bool { return p.enqueue(frames, true) }

// SendWait provides backpressure to callers that stream request bodies.
func (p *Peer) SendWait(ctx context.Context, f Frame) error {
	written := make(chan struct{})
	if err := ctx.Err(); err != nil {
		return err
	}
	if !p.enqueueBatch([]Frame{f}, false, written) {
		return io.ErrClosedPipe
	}
	select {
	case <-written:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-p.Done():
		return io.ErrClosedPipe
	}
}

func (p *Peer) enqueue(frames []Frame, replay bool) bool {
	return p.enqueueBatch(frames, replay, nil)
}

func (p *Peer) enqueueBatch(frames []Frame, replay bool, written chan struct{}) bool {
	size := 0
	for _, f := range frames {
		size += len(f.Payload) + frameHeader
	}
	p.mu.Lock()
	select {
	case <-p.done:
		p.mu.Unlock()
		return false
	default:
	}
	if (!replay && p.bytes+size > 4<<20) || (replay && p.replayBytes+size > 2*MaxReplay) {
		p.mu.Unlock()
		p.Close()
		return false
	}
	p.queue = append(p.queue, writeBatch{frames: frames, bytes: size, replay: replay, written: written})
	if replay {
		p.replayBytes += size
	} else {
		p.bytes += size
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
	p.mu.Unlock()
	return true
}

func (p *Peer) write() {
	defer p.Close()
	for {
		p.mu.Lock()
		if len(p.queue) == 0 {
			p.mu.Unlock()
			select {
			case <-p.wake:
				continue
			case <-p.done:
				return
			}
		}
		batch := p.queue[0]
		p.queue[0] = writeBatch{}
		p.queue = p.queue[1:]
		p.mu.Unlock()
		for _, f := range batch.frames {
			_ = p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := WriteFrame(p.conn, f); err != nil {
				return
			}
		}
		p.mu.Lock()
		if batch.replay {
			p.replayBytes -= batch.bytes
		} else {
			p.bytes -= batch.bytes
		}
		p.mu.Unlock()
		if batch.written != nil {
			close(batch.written)
		}
	}
}
