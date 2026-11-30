package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/ohssh/internal/store"
	"github.com/tangoui/tango/sys/pty"
)

type Process interface {
	io.ReadWriteCloser
	Resize(int, int, int, int) error
	Wait() (int, error)
	Signal(os.Signal) error
}

type Daemon struct {
	mu                sync.Mutex
	state             model.State
	store             *store.Store
	start             func(pty.Options) (Process, error)
	terminals         map[string]*terminal
	conns             map[net.Conn]struct{}
	peers             map[*ipc.Peer]struct{}
	listener          net.Listener
	instance          string
	eventSeq          atomic.Uint64
	stopOnce          sync.Once
	stopping, done    chan struct{}
	changes           chan struct{}
	stopErr           error
	attentionWatchers map[*ipc.Peer]uint64
	attentionFocus    map[streamKey]string
	deliveryWake      chan struct{}
}

func Open(db *store.Store, start func(pty.Options) (Process, error)) (*Daemon, error) {
	state, err := db.Load()
	if err != nil {
		return nil, err
	}
	if start == nil {
		start = func(o pty.Options) (Process, error) { return pty.Start(o) }
	}
	return &Daemon{
		state: state, store: db, start: start, instance: rand.Text(),
		terminals: make(map[string]*terminal), conns: make(map[net.Conn]struct{}), peers: make(map[*ipc.Peer]struct{}),
		stopping: make(chan struct{}), done: make(chan struct{}), changes: make(chan struct{}, 1),
		attentionWatchers: make(map[*ipc.Peer]uint64), attentionFocus: make(map[streamKey]string), deliveryWake: make(chan struct{}, 1),
	}, nil
}

func (d *Daemon) Done() <-chan struct{}    { return d.done }
func (d *Daemon) Changes() <-chan struct{} { return d.changes }

func (d *Daemon) SetSettings(settings model.Settings) error {
	result := d.mutate(ipc.Control{Op: "settings", Settings: settings})
	if result.Error != "" {
		return errors.New(result.Error)
	}
	return nil
}

func (d *Daemon) State() model.State {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state.Clone()
}

func (d *Daemon) Serve(listener net.Listener) error {
	defer listener.Close()
	d.mu.Lock()
	select {
	case <-d.stopping:
		d.mu.Unlock()
		return net.ErrClosed
	default:
	}
	d.listener = listener
	d.mu.Unlock()
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		d.mu.Lock()
		select {
		case <-d.stopping:
			conn.Close()
			d.mu.Unlock()
			return net.ErrClosed
		default:
		}
		if len(d.conns) >= 32 {
			conn.Close()
			d.mu.Unlock()
			continue
		}
		d.conns[conn] = struct{}{}
		d.mu.Unlock()
		go d.handle(conn)
	}
}

func (d *Daemon) handle(conn net.Conn) {
	defer func() {
		conn.Close()
		d.mu.Lock()
		delete(d.conns, conn)
		d.mu.Unlock()
	}()
	welcome, err := ipc.ServerHandshake(conn, d.instance)
	if err != nil {
		return
	}
	p := ipc.NewPeer(conn)
	streams := make(map[uint64]*terminal)
	d.mu.Lock()
	d.peers[p] = struct{}{}
	d.mu.Unlock()
	defer func() {
		p.Close()
		d.mu.Lock()
		delete(d.peers, p)
		d.unwatchAttention(p)
		d.mu.Unlock()
		for id, t := range streams {
			t.detach(p, id)
		}
	}()
	for {
		f, err := p.Read()
		if err != nil {
			return
		}
		switch f.Kind {
		case ipc.Request:
			if f.ID == 0 {
				return
			}
			var request ipc.Control
			if ipc.Decode(f.Payload, &request) != nil {
				return
			}
			result := d.control(p, streams, welcome.Capabilities, request)
			if !p.Send(ipc.Marshal(ipc.Response, f.ID, 0, 0, result)) {
				return
			}
		case ipc.Input:
			t := streams[f.Stream]
			if t == nil || len(f.Payload) > 64<<10 {
				return
			}
			err := t.input(p, f.Stream, f.Payload)
			if err != nil && !errors.Is(err, io.ErrClosedPipe) {
				return
			}
			if err == nil && !automaticFocusInput(f.Payload) {
				_ = d.readAttention(t.paneID, 0)
			}
		default:
			return
		}
	}
}

func (d *Daemon) control(p *ipc.Peer, streams map[uint64]*terminal, caps uint64, r ipc.Control) ipc.Result {
	switch r.Op {
	case "notifyEvent":
		if caps&ipc.AttentionV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return fail(d.receiveHook(r.SessionID, r.PaneID, r.Hook))
	case "attentionSync", "attentionAck", "attentionRead", "attentionFocus":
		if caps&ipc.AttentionV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.attentionControl(p, streams, r)
	case "list":
		state := d.State()
		return ipc.Result{State: &state}
	case "attach":
		d.mu.Lock()
		t := d.terminals[r.PaneID]
		d.mu.Unlock()
		if t == nil {
			return ipc.Result{Code: "terminal-unavailable", Error: "terminal is unavailable"}
		}
		if r.StreamID == 0 || streams[r.StreamID] != nil {
			return fail(ipc.ErrProtocol)
		}
		if err := t.attach(p, r.StreamID, !r.LiveOnly && caps&ipc.ReplayV1 != 0); err != nil {
			return fail(err)
		}
		streams[r.StreamID] = t
		return ipc.Result{}
	case "detach", "viewport", "focus":
		t := streams[r.StreamID]
		if t == nil {
			return fail(errors.New("terminal stream is closed"))
		}
		switch r.Op {
		case "detach":
			_ = d.setAttentionFocus(streamKey{p, r.StreamID}, t, false)
			t.detach(p, r.StreamID)
			delete(streams, r.StreamID)
		case "viewport":
			return fail(t.viewport(p, r.StreamID, r.Grid))
		case "focus":
			return fail(t.focus(p, r.StreamID))
		}
		return ipc.Result{}
	default:
		return d.mutate(r)
	}
}

func fail(err error) ipc.Result {
	if err == nil {
		return ipc.Result{}
	}
	return ipc.Result{Error: err.Error()}
}

func (d *Daemon) mutate(r ipc.Control) ipc.Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	select {
	case <-d.stopping:
		return fail(net.ErrClosed)
	default:
	}
	if r.Revision != nil && *r.Revision != d.state.Revision {
		return ipc.Result{Code: "stale", Error: "refresh the session list and try again"}
	}
	next := d.state.Clone()
	session := next.Session(r.SessionID)
	var added, removed *terminal
	var closing []*terminal
	result := ipc.Result{SessionID: r.SessionID, PaneID: r.PaneID}
	var err error
	switch r.Op {
	case "create":
		if strings.TrimSpace(r.Name) == "" {
			r.Name = model.DefaultSessionName(r.Dir, r.Command, next.Sessions)
		}
		var entry model.Session
		entry, added, err = d.create(r)
		if err == nil {
			next.Settings.Recents = append([]string{entry.Dir}, slices.DeleteFunc(next.Settings.Recents, func(s string) bool { return s == entry.Dir })...)
			next.Settings.Recents = next.Settings.Recents[:min(8, len(next.Settings.Recents))]
			next.Sessions = append(next.Sessions, entry)
			result.SessionID, result.PaneID = entry.ID, entry.Panes[0].ID
		}
	case "renameSession":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		name := strings.TrimSpace(r.Name)
		if name == "" || len(name) > 256 {
			return fail(errors.New("invalid session name"))
		}
		session.Name = name
	case "closeSession":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		for _, pane := range session.Panes {
			if next.Attention.Forget(pane.ID) {
				next.Attention.Revision++
			}
			if terminal := d.terminals[pane.ID]; terminal != nil {
				closing = append(closing, terminal)
			}
		}
		next.Sessions = slices.DeleteFunc(next.Sessions, func(s model.Session) bool { return s.ID == r.SessionID })
	case "split":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		var pane model.Pane
		pane, added, err = d.newPane(session.ID, session.Dir, model.Command{Kind: model.Shell}, rand.Text(), "")
		if err == nil {
			err = session.Split(r.PaneID, rand.Text(), r.Direction, pane)
			result.PaneID = pane.ID
		}
	case "closePane":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		var empty bool
		empty, err = session.ClosePane(r.PaneID)
		if err == nil && next.Attention.Forget(r.PaneID) {
			next.Attention.Revision++
		}
		if empty {
			for i := range next.Sessions {
				if next.Sessions[i].ID == r.SessionID {
					next.Sessions = append(next.Sessions[:i], next.Sessions[i+1:]...)
					break
				}
			}
		}
		removed = d.terminals[r.PaneID]
	case "resizeSplit":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		err = session.ResizeSplit(r.NodeID, r.Ratio)
	case "restartPane":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		pane := session.Pane(r.PaneID)
		if pane == nil || pane.Status == model.Running {
			return fail(errors.New("terminal cannot be restarted"))
		}
		*pane, added, err = d.newPane(session.ID, session.Dir, pane.Command, r.PaneID, pane.AgentID)
		removed = d.terminals[r.PaneID]
	case "settings":
		next.Settings = r.Settings
	default:
		return fail(fmt.Errorf("unknown operation %q", r.Op))
	}
	if err == nil {
		err = d.save(next)
	}
	if err != nil {
		if added != nil {
			added.retire()
		}
		return fail(err)
	}
	if removed != nil {
		d.dropPaneFocus(r.PaneID)
		delete(d.terminals, r.PaneID)
		removed.retire()
	}
	for _, terminal := range closing {
		d.dropPaneFocus(terminal.paneID)
		delete(d.terminals, terminal.paneID)
		terminal.retire()
	}
	if added != nil {
		d.terminals[result.PaneID] = added
		go added.run(func(code int) { d.finished(result.SessionID, result.PaneID, added, code) })
		go d.watchApproval(added)
	}
	result.State = new(d.state.Clone())
	return result
}

func (d *Daemon) save(next model.State) error {
	next.Revision++
	return d.saveState(next)
}

func (d *Daemon) saveState(next model.State) error {
	attentionChanged := d.state.Attention.Revision != next.Attention.Revision
	frame := ipc.Marshal(ipc.State, 0, 0, 0, next)
	if len(frame.Payload)+64 > ipc.MaxFrame {
		return fmt.Errorf("session state exceeds IPC limit")
	}
	if err := d.store.Save(next); err != nil {
		return err
	}
	d.state = next
	select {
	case d.changes <- struct{}{}:
	default:
	}
	frame.Sequence = d.eventSeq.Add(1)
	for p := range d.peers {
		p.Send(frame)
	}
	if attentionChanged {
		attention := ipc.Marshal(ipc.Attention, 0, 0, next.Attention.Sequence, next.Attention)
		for p := range d.attentionWatchers {
			p.Send(attention)
		}
		select {
		case d.deliveryWake <- struct{}{}:
		default:
		}
	}
	return nil
}

func (d *Daemon) finished(sessionID, paneID string, term *terminal, code int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	select {
	case <-d.stopping:
		return
	default:
	}
	if d.terminals[paneID] != term {
		return
	}
	next := d.state.Clone()
	pane := next.Session(sessionID).Pane(paneID)
	pane.Status, pane.ExitCode = model.Exited, code
	if err := d.save(next); err != nil {
		log.Printf("save process exit: %v", err)
	}
}

func (d *Daemon) Shutdown(ctx context.Context) error {
	d.stopOnce.Do(func() {
		close(d.stopping)
		go d.shutdown()
	})
	select {
	case <-d.done:
		return d.stopErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *Daemon) shutdown() {
	defer close(d.done)
	d.mu.Lock()
	if d.listener != nil {
		d.listener.Close()
	}
	for c := range d.conns {
		c.Close()
	}
	next := d.state.Clone()
	if next.MarkInterrupted() {
		d.stopErr = d.save(next)
	}
	terminals := make([]*terminal, 0, len(d.terminals))
	for _, t := range d.terminals {
		terminals = append(terminals, t)
	}
	d.mu.Unlock()
	for _, t := range terminals {
		t.retire()
	}
	for _, t := range terminals {
		<-t.reaped
	}
}
