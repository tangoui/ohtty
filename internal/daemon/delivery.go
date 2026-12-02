package daemon

import (
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/model"
)

type Notifier interface {
	Send(title string, event model.AttentionEvent, silent bool) (string, error)
	Remove(id string) error
}

func (d *Daemon) RunNotifications(n Notifier) {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		for d.deliverOne(n) {
		}
		select {
		case <-d.stopping:
			return
		case <-d.deliveryWake:
		case <-timer.C:
		}
	}
}

func (d *Daemon) deliverOne(n Notifier) bool {
	d.mu.Lock()
	select {
	case <-d.stopping:
		d.mu.Unlock()
		return false
	default:
	}
	if len(d.externalNotices) > 0 {
		event := d.externalNotices[0]
		d.externalNotices = d.externalNotices[1:]
		settings := d.state.Settings.Notifications
		d.mu.Unlock()
		if !settings.ExternalDisabled && (settings.RepeatHostAlerts || !event.TerminalHost.Orca()) &&
			settings.Allows(event.Reason, "", time.Now()) {
			_, _ = n.Send("外部终端 · "+event.Source, event, !settings.PlaySound())
		}
		return true
	}
	next := d.state.Clone()
	if len(next.Attention.Withdraw) > 0 {
		pending := slices.Clone(next.Attention.Withdraw)
		d.mu.Unlock()
		for _, id := range pending {
			if n.Remove(id) != nil {
				continue
			}
			d.mu.Lock()
			now := d.state.Clone()
			now.Attention.Withdraw = slices.DeleteFunc(now.Attention.Withdraw, func(v string) bool { return v == id })
			err := d.saveAttention(now, false)
			d.mu.Unlock()
			if err != nil {
				return false
			}
		}
		d.mu.Lock()
		next = d.state.Clone()
	}
	for _, event := range next.Attention.Unread() {
		if event.Attempted {
			continue
		}
		event.Attempted = true
		next.Attention.Latest[event.PaneID] = event
		allowed := next.Settings.Notifications.Allows(event.Reason, event.SessionID, event.At) && !d.isFocused(event.PaneID)
		session := next.Session(event.SessionID)
		silent := !next.Settings.Notifications.PlaySound()
		if err := d.saveAttention(next, false); err != nil {
			d.mu.Unlock()
			return false
		}
		d.mu.Unlock()
		if !allowed || session == nil {
			return true
		}
		id, err := n.Send(session.Name, event, silent)
		if err != nil || id == "" {
			return true
		}
		d.mu.Lock()
		now := d.state.Clone()
		latest, found := now.Attention.Latest[event.PaneID]
		if !found || !latest.Unread || latest.Sequence != event.Sequence {
			now.Attention.QueueWithdrawal(id)
		} else {
			latest.DeliveredID = id
			now.Attention.Latest[event.PaneID] = latest
		}
		err = d.saveAttention(now, false)
		d.mu.Unlock()
		if err != nil {
			_ = n.Remove(id)
		}
		return true
	}
	d.mu.Unlock()
	return false
}

// OpenAttention resolves a notification target using the live layout. Only
// the exact event that produced the notification may be acknowledged.
func (d *Daemon) OpenAttention(session, tab, pane string, sequence uint64) (string, string, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.state.Session(session)
	if s == nil {
		return "", "", ""
	}
	if pane != "" && s.Pane(pane) == nil {
		// Older notifications encoded the chat tab as the pane.
		if legacy := s.Tab(pane); legacy != nil && legacy.Kind == model.ChatTab {
			tab, pane = legacy.ID, ""
		} else {
			return session, "", ""
		}
	}
	key := pane
	if owner := s.TabForPane(pane); owner != nil {
		tab = owner.ID
	} else if selected := s.Tab(tab); selected != nil {
		if key == "" {
			key = selected.ID
		}
	} else {
		tab = ""
	}
	if current := d.state.Attention.Latest[key]; sequence != 0 && current.Unread &&
		current.Sequence == sequence && current.SessionID == session {
		next := d.state.Clone()
		next.Attention.Read(key, sequence)
		_ = d.saveAttention(next, true)
	}
	return session, tab, pane
}

func (d *Daemon) MuteFor(duration time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	next.Settings.Notifications.MutedUntil = time.Now().Add(duration)
	return d.save(next)
}
