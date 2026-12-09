package window

import "time"

const (
	gitWatchBackoff = 3 * time.Second
	gitWatchQuiet   = 2 * time.Second
	gitWatchBurst   = 5
)

type gitWatchThrottle struct {
	due, lastEvent, lastRun time.Time
	streak                  int
	meta                    bool
	changed                 map[string]bool
}

func (t *gitWatchThrottle) request(now time.Time, meta bool, files []string) {
	quiet := !t.lastEvent.IsZero() && now.Sub(t.lastEvent) >= gitWatchQuiet
	if quiet {
		t.streak = 0
	}
	t.lastEvent = now
	if t.due.IsZero() || quiet {
		t.due = now.Add(gitRefreshDelay)
		if backoff := t.lastRun.Add(gitWatchBackoff); t.streak >= gitWatchBurst && backoff.After(t.due) {
			t.due = backoff
		}
	}
	t.meta = t.meta || meta
	if len(files) != 0 && t.changed == nil {
		t.changed = make(map[string]bool)
	}
	for _, name := range files {
		if len(t.changed) >= 2048 && !t.changed[name] {
			t.meta = true
			break
		}
		t.changed[name] = true
	}
}

func (t *gitWatchThrottle) take(now time.Time, busy bool) (run, meta bool, changed map[string]bool) {
	if busy || t.due.IsZero() || now.Before(t.due) {
		return false, false, nil
	}
	t.lastRun = now
	t.streak = min(t.streak+1, gitWatchBurst)
	meta, changed = t.meta, t.changed
	t.clearPending()
	return true, meta, changed
}

func (t *gitWatchThrottle) dueAt() time.Time { return t.due }

func (t *gitWatchThrottle) clearPending() {
	t.due, t.meta, t.changed = time.Time{}, false, nil
}
