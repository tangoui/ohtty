package daemon

import (
	"time"

	"github.com/tangoui/ohssh/internal/agent"
	"github.com/tangoui/ohssh/internal/model"
)

func (d *Daemon) chatAttentionLoop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-d.stopping:
			return
		case <-tick.C:
			for _, conversation := range d.State().Conversations {
				if conversation.Owner.Surface != "chat" {
					continue
				}
				page, err := d.chatJournal.Read(conversation.ID, conversation.AttentionCursor, 128)
				if err == nil && len(page.Events) > 0 {
					d.publishChatAttention(conversation, page.Events)
				}
			}
		}
	}
}

func (d *Daemon) publishChatAttention(conversation model.Conversation, events []agent.ChatEvent) {
	d.mu.Lock()
	defer d.mu.Unlock()
	current, ok := d.state.Conversations[conversation.ID]
	if !ok || current.Owner != conversation.Owner {
		return
	}
	next := d.state.Clone()
	var tabID, sessionID string
	for _, session := range next.Sessions {
		for _, tab := range session.Tabs {
			if tab.ConversationID == conversation.ID {
				tabID, sessionID = tab.ID, session.ID
				break
			}
		}
		if tabID != "" {
			break
		}
	}
	if tabID == "" {
		return
	}
	previousCursor := current.AttentionCursor
	changed := false
	for _, event := range events {
		if event.Seq <= current.AttentionCursor {
			continue
		}
		current.AttentionCursor = event.Seq
		reason := map[string]model.Reason{"question": model.Answer, "approval": model.Approval, "done": model.Done}[event.Kind]
		if event.Kind == "answered" {
			if next.Attention.Latest[tabID].ToolUseID == event.Request {
				changed = next.Attention.Forget(tabID) || changed
			}
		}
		if reason != "" {
			next.Attention.Publish(model.AttentionEvent{PaneID: tabID, TabID: tabID, SessionID: sessionID, HostID: current.Key.HostID,
				Reason: reason, Source: string(current.Key.AgentID), Summary: model.SafeSummary(event.Text), ToolUseID: event.Request, At: time.Now()}, d.isFocused(tabID))
			changed = true
			if reason == model.Done {
				d.gitChangedLocked(sessionID)
			}
		}
	}
	if current.AttentionCursor == previousCursor {
		return
	}
	next.Conversations[current.ID] = current
	if changed {
		next.Attention.Revision++
	}
	_ = d.save(next)
}
