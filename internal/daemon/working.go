package daemon

import (
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/model"
)

// workingQuiet is how long an agent that drew its busy line must stay quiet,
// without the line, before its turn counts as over. Working agents redraw a
// timer every second.
const workingQuiet = 3 * time.Second

// setWorkingLocked records whether the agent in a terminal's pane is in the
// middle of a turn. The window spins the pane's status while it is.
func (d *Daemon) setWorkingLocked(t *terminal, working bool) {
	owner := sessionOwningPane(&d.state, t.sessionID, t.paneID)
	if owner == nil {
		return
	}
	pane := owner.Pane(t.paneID)
	if pane == nil || pane.Working == working {
		return
	}
	if !working {
		t.turnSawBusy = false
	}
	next := d.state.Clone()
	sessionOwningPane(&next, owner.ID, t.paneID).Pane(t.paneID).Working = working
	_ = d.save(next)
}

// trackWorkingLocked follows the agent's busy line ("esc to interrupt"). It
// starts the working state for agents without prompt hooks and ends it when
// the agent was interrupted, which sends no Stop hook.
func (d *Daemon) trackWorkingLocked(t *terminal, pane *model.Pane, latest model.AttentionEvent, screen string, lastOutput time.Time) {
	if pane == nil {
		return
	}
	switch {
	case screenShowsBusy(screen):
		t.turnSawBusy = true
		if !pane.Working && latest.Reason != model.Approval && latest.Reason != model.Answer {
			d.setWorkingLocked(t, true)
		}
	case pane.Working && t.turnSawBusy && time.Since(lastOutput) >= workingQuiet:
		d.setWorkingLocked(t, false)
	}
}

func screenShowsBusy(screen string) bool {
	lower := strings.ToLower(screen)
	return strings.Contains(lower, "esc to interrupt") || strings.Contains(lower, "esc interrupt")
}
