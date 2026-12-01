package ipc

import (
	"net"
	"sync"
	"time"
)

type writeBatch struct {
	frames []Frame
	bytes  int
	replay bool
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

func (p *Peer) Send(f Frame) bool { return p.enqueue([]Frame{f}, false) }

// SendInspection sends one bounded, contiguous response over an inspection connection.
func (p *Peer) SendInspection(frames []Frame) bool { return p.enqueue(frames, len(frames) > 1) }

// SendReplay queues a contiguous prelude without charging its size to the
// incremental output queue. It also keeps trailing output behind the replay.
func (p *Peer) SendReplay(frames []Frame) bool { return p.enqueue(frames, true) }

func (p *Peer) enqueue(frames []Frame, replay bool) bool {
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
	p.queue = append(p.queue, writeBatch{frames: frames, bytes: size, replay: replay})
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
	}
}
