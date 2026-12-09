package daemon

import (
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

type hookEvent struct {
	agent                               model.CommandKind
	reason                              model.Reason
	session, turn, tool, event, summary string
}

type hookArrival struct {
	event  hookEvent
	origin string
	at     time.Time
}

type hookDedup struct {
	recent []hookArrival
}

func (d *hookDedup) duplicate(report ipc.HookReport, now time.Time) bool {
	event := hookEvent{agent: report.Agent, reason: report.Reason, session: report.AgentID,
		turn: report.TurnID, tool: report.ToolUseID, event: report.Event, summary: report.Summary}
	if event.turn != "" && event.reason == model.Done {
		event.tool, event.event, event.summary = "", "", ""
	}
	if event.tool != "" && (event.reason == model.Approval || event.reason == model.Answer) {
		event.event, event.summary = "", ""
	}
	for index := len(d.recent) - 1; index >= 0; index-- {
		previous := d.recent[index]
		if previous.event != event {
			continue
		}
		age := now.Sub(previous.at)
		if (event.turn != "" || event.tool != "") && age < 5*time.Minute {
			return true
		}
		if previous.origin != report.Origin && age < 3*time.Second {
			d.recent = append(d.recent[:index], d.recent[index+1:]...)
			return true
		}
	}
	if len(d.recent) >= 24 {
		d.recent = d.recent[1:]
	}
	d.recent = append(d.recent, hookArrival{event: event, origin: report.Origin, at: now})
	return false
}

func (d *hookDedup) prompt() {
	// A new input ends any heuristic pairing window. Turn IDs still match late
	// reports of an earlier completed turn.
	keep := d.recent[:0]
	for _, arrival := range d.recent {
		if arrival.event.turn != "" {
			keep = append(keep, arrival)
		}
	}
	d.recent = keep
}
