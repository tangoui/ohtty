package window

import (
	"strings"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/model"
)

func (v *chatView) mergeTerminalHistory(events []agent.ChatEvent) {
	if v.title == "" {
		v.title = model.ChatHistoryTitle(events)
	}
	for _, event := range events {
		if event.Seq > v.terminalCursor {
			event.Kind = strings.TrimPrefix(event.Kind, "history-")
			v.terminalHistory = appendChatToolEvent(v.terminalHistory, event)
			v.terminalCursor = event.Seq
		}
	}
}

func appendChatToolEvent(rows []agent.ChatEvent, event agent.ChatEvent) []agent.ChatEvent {
	if event.Item != "" && (event.Kind == "tool" || event.Kind == "tool-result") {
		for i := len(rows) - 1; i >= 0; i-- {
			previous := &rows[i]
			if previous.Kind == "tool" && previous.Item == event.Item {
				if event.Detail != "" {
					previous.Detail = event.Detail
				}
				if event.ExitCode != nil {
					previous.ExitCode = event.ExitCode
				}
				return rows
			}
		}
	}
	if event.Kind == "tool-result" {
		return rows
	}
	return append(rows, event)
}

func (v *chatView) merge(events []agent.ChatEvent) {
	for _, event := range events {
		if event.Seq <= v.cursor {
			continue
		}
		v.cursor = event.Seq
		event.Kind = strings.TrimPrefix(event.Kind, "history-")
		if v.title == "" {
			v.title = model.ChatHistoryTitle([]agent.ChatEvent{event})
		}
		switch event.Kind {
		case "notice":
			if event.ID != v.noticeID {
				v.notice, v.noticeID = model.SafeSummary(event.Text), event.ID
				v.noticeDetail, v.noticeOpen = strings.TrimSpace(event.Detail), false
			}
			continue
		case "approval", "question":
			// Live requests are rendered once from the host snapshot.
			continue
		case "delta", "message":
			if event.Item != "" && event.Role != "user" {
				for i := len(v.rows) - 1; i >= 0; i-- {
					previous := &v.rows[i]
					if previous.Kind != "delta" || previous.Item != event.Item || previous.Turn != event.Turn {
						continue
					}
					if event.Kind == "message" {
						*previous = event
					} else {
						previous.Text += event.Text
					}
					event.Kind = ""
					break
				}
			}
		case "user-pending":
			if v.pendingDrafts == nil {
				v.pendingDrafts = make(map[string]string)
			}
			v.pendingDrafts[strings.TrimPrefix(event.ID, "draft:")] = event.Text
			continue
		case "user":
			delete(v.pendingDrafts, strings.TrimPrefix(event.ID, "delivery:"))
		case "delivery-unknown":
			delete(v.pendingDrafts, strings.TrimPrefix(event.ID, "delivery:"))
			if v.draft == "" {
				v.draft = event.Text
			}
		case "session", "accepted", "working", "answered", "done", "host-exited":
			continue
		}
		if event.Kind != "" {
			v.rows = appendChatToolEvent(v.rows, event)
		}
	}
	if len(v.rows) > 700 {
		v.rows = append([]agent.ChatEvent(nil), v.rows[len(v.rows)-700:]...)
	}
}
