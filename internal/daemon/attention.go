package daemon

import (
	"errors"
	"time"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

func (d *Daemon) Attention() model.Attention {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state.Attention.Clone()
}

func (d *Daemon) publishAttention(event model.AttentionEvent) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.publishAttentionLocked(event)
}

func (d *Daemon) publishAttentionLocked(event model.AttentionEvent) error {
	session := d.state.Session(event.SessionID)
	if session == nil || session.Pane(event.PaneID) == nil || event.Reason.Priority() == 0 {
		return ipc.ErrProtocol
	}
	next := d.state.Clone()
	event.HostID = session.HostID
	if tab := session.TabForPane(event.PaneID); tab != nil {
		event.TabID = tab.ID
	}
	event.Summary = model.SafeSummary(event.Summary)
	if event.At.IsZero() {
		event.At = time.Now()
	}
	next.Attention.Publish(event, d.isFocused(event.PaneID))
	return d.saveAttention(next, true)
}

func (d *Daemon) saveAttention(next model.State, publish bool) error {
	select {
	case <-d.stopping:
		return errors.New("daemon is stopping")
	default:
	}
	if publish {
		next.Attention.Revision++
	}
	frame := ipc.Marshal(ipc.Attention, 0, 0, next.Attention.Sequence, next.Attention)
	if len(frame.Payload)+64 > ipc.MaxFrame {
		return ipc.ErrFrameSize
	}
	if err := d.store.Save(next); err != nil {
		return err
	}
	d.state = next
	if publish {
		for peer := range d.attentionWatchers {
			peer.Send(frame)
		}
	}
	select {
	case d.changes <- struct{}{}:
	default:
	}
	select {
	case d.deliveryWake <- struct{}{}:
	default:
	}
	return nil
}

func (d *Daemon) readAttention(pane string, seq uint64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	current := d.state.Attention.Latest[pane]
	if !current.Unread || (seq != 0 && current.Sequence != seq) {
		return nil
	}
	next := d.state.Clone()
	if !next.Attention.Read(pane, seq) {
		return nil
	}
	return d.saveAttention(next, true)
}

func (d *Daemon) updateNotifications(through uint64, clear bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if through > d.state.Attention.Sequence {
		return ipc.ErrProtocol
	}
	next := d.state.Clone()
	changed := false
	for key, event := range next.Attention.Latest {
		if event.Sequence <= through && next.Attention.Read(key, event.Sequence) {
			changed = true
		}
	}
	if clear && through > next.Attention.ClearedThrough {
		next.Attention.ClearedThrough = through
		changed = true
	}
	if changed {
		return d.saveAttention(next, true)
	}
	return nil
}

func (d *Daemon) setAttentionFocus(key streamKey, t *terminal, active, preserveUnread bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.terminals[t.paneID] != t {
		return nil
	}
	if !active {
		delete(d.attentionFocus, key)
		return nil
	}
	d.attentionFocus[key] = t.paneID
	if preserveUnread {
		return nil
	}
	next := d.state.Clone()
	if next.Attention.Read(t.paneID, 0) {
		return d.saveAttention(next, true)
	}
	return nil
}

func (d *Daemon) isFocused(pane string) bool {
	for _, focused := range d.attentionFocus {
		if focused == pane {
			return true
		}
	}
	return false
}

func (d *Daemon) unwatchAttention(peer *ipc.Peer) {
	delete(d.attentionWatchers, peer)
	for key := range d.attentionFocus {
		if key.peer == peer {
			delete(d.attentionFocus, key)
		}
	}
}

func (d *Daemon) dropPaneFocus(pane string) {
	for key, focused := range d.attentionFocus {
		if focused == pane {
			delete(d.attentionFocus, key)
		}
	}
}

func (d *Daemon) attentionControl(p *ipc.Peer, streams map[uint64]*terminal, r ipc.Control) ipc.Result {
	switch r.Op {
	case "attentionSync":
		d.mu.Lock()
		defer d.mu.Unlock()
		if r.Sequence > d.state.Attention.Sequence {
			return fail(ipc.ErrProtocol)
		}
		d.attentionWatchers[p] = r.Sequence
		snapshot := d.state.Attention.Clone()
		return ipc.Result{Attention: &snapshot}
	case "attentionAck":
		d.mu.Lock()
		defer d.mu.Unlock()
		if prior, ok := d.attentionWatchers[p]; ok && r.Sequence >= prior && r.Sequence <= d.state.Attention.Sequence {
			d.attentionWatchers[p] = r.Sequence
		}
		return ipc.Result{}
	case "attentionRead":
		return fail(d.readAttention(r.PaneID, r.Sequence))
	case "attentionReadAll", "attentionClear":
		return fail(d.updateNotifications(r.Sequence, r.Op == "attentionClear"))
	case "attentionOpen":
		session, tab, pane := d.OpenAttention(r.SessionID, r.TabID, r.PaneID, r.Sequence)
		return ipc.Result{SessionID: session, TabID: tab, PaneID: pane}
	case "attentionFocus":
		t := streams[r.StreamID]
		if t == nil {
			return fail(ipc.ErrProtocol)
		}
		return fail(d.setAttentionFocus(streamKey{p, r.StreamID}, t, r.Active, r.PreserveUnread))
	}
	return fail(ipc.ErrProtocol)
}

func automaticFocusInput(b []byte) bool {
	switch string(b) {
	case "\x1b[I", "\x1b[O":
		return true
	default:
		return len(b) == 0
	}
}
