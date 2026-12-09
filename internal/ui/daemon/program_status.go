package daemon

import (
	"bytes"
	"strings"
	"time"

	agentcatalog "github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agenthook"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

// OSC 7501 lets a program report its status to the terminal:
// ESC ] 7501 ; state=<state>[:kind=<kind>]:app=<app>[:id=<task>] ST.
// Muse, Ante and DeepSeek Harness send it whether or not they have hooks.
var statusIntroducer = []byte("\x1b]7501;")

// statusReply answers the query `ESC ] 7501 ; ? ST` that programs send
// before reporting.
const statusReply = "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\"

// programStatus is one top-level status report.
type programStatus struct {
	state, kind, app string
}

// statusScanner finds OSC 7501 sequences in terminal output. A sequence may
// span reads, so an unfinished one is carried to the next.
type statusScanner struct {
	pending []byte
}

const maxStatusSequence = 512

func (s *statusScanner) scan(b []byte) (statuses []programStatus, probed bool) {
	data := b
	if len(s.pending) > 0 {
		data = append(s.pending, b...)
		s.pending = nil
	}
	for {
		start := bytes.Index(data, statusIntroducer)
		if start < 0 {
			// Keep a tail that may begin an introducer split across reads.
			for n := min(len(statusIntroducer)-1, len(data)); n > 0; n-- {
				if bytes.HasPrefix(statusIntroducer, data[len(data)-n:]) {
					s.pending = bytes.Clone(data[len(data)-n:])
					break
				}
			}
			return statuses, probed
		}
		body := data[start+len(statusIntroducer):]
		end, size := bytes.IndexByte(body, '\a'), 1
		if st := bytes.Index(body, []byte("\x1b\\")); st >= 0 && (end < 0 || st < end) {
			end, size = st, 2
		}
		if end < 0 {
			if len(data)-start <= maxStatusSequence {
				s.pending = bytes.Clone(data[start:])
			}
			return statuses, probed
		}
		payload := string(body[:end])
		data = body[end+size:]
		if payload == "?" {
			probed = true
		} else if status, ok := parseProgramStatus(payload); ok {
			statuses = append(statuses, status)
		}
	}
}

func parseProgramStatus(payload string) (programStatus, bool) {
	var status programStatus
	for _, field := range strings.Split(payload, ":") {
		key, value, _ := strings.Cut(field, "=")
		switch key {
		case "state":
			status.state = value
		case "kind":
			status.kind = value
		case "app":
			status.app = value
		case "id":
			// Subtasks report through their parent.
			if value != "" {
				return programStatus{}, false
			}
		}
	}
	return status, status.state != ""
}

// handleProgramStatus raises the alerts that OSC 7501 reports for agents
// whose hooks ohtty does not install; agents with hooks report through them.
func (d *Daemon) handleProgramStatus(t *terminal, statuses []programStatus) {
	for _, status := range statuses {
		agent := model.CommandKind(agentcatalog.DetectProgram(status.app))
		if agent == "" {
			agent = t.agentKind
		}
		if agent == "" || agent == model.Shell {
			continue
		}
		if _, hooked := agenthook.HookAlerts(string(agent)); hooked {
			continue
		}
		report := ipc.HookReport{Agent: agent, Instance: t.instance, Origin: statusOrigin, Event: statusOrigin}
		switch status.state {
		case "done":
			report.Reason = model.Done
		case "error":
			report.Reason = model.Failure
		case "blocked":
			report.Reason = model.Answer
			if status.kind == "permission" {
				report.Reason = model.Approval
			}
		case "working", "idle", "clear":
			report.ClearApproval = true
		default:
			continue
		}
		_ = d.receiveHook(t.sessionID, t.paneID, report)
		if report.ClearApproval {
			d.mu.Lock()
			if d.terminals[t.paneID] == t {
				d.setWorkingLocked(t, status.state == "working")
			}
			d.mu.Unlock()
		}
	}
}

const statusOrigin = "osc7501"

// duplicateStatus reports whether an alert of an agent that ohtty hears
// through OSC 7501 repeats one that hooks or OSC 7501 raised moments ago.
func duplicateStatus(current model.AttentionEvent, report ipc.HookReport, now time.Time) bool {
	if _, hooked := agenthook.HookAlerts(string(report.Agent)); hooked {
		return false
	}
	return current.Source == string(report.Agent) && current.Reason == report.Reason && now.Sub(current.At) < 5*time.Second
}
