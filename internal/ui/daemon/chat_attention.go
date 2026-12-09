package daemon

import (
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/model"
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
	target := chatTarget(next, conversation.ID)
	if target.TabID == "" {
		return
	}
	attentionID := target.PaneID
	if attentionID == "" {
		attentionID = target.TabID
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
			if next.Attention.Latest[attentionID].ToolUseID == event.Request {
				changed = next.Attention.Forget(attentionID) || changed
			}
		}
		if reason != "" {
			next.Attention.Publish(model.AttentionEvent{PaneID: attentionID, TabID: target.TabID, SessionID: target.SessionID, HostID: current.Key.HostID,
				Reason: reason, Source: string(current.Key.AgentID), Summary: model.SafeSummary(event.Text), ToolUseID: event.Request, At: time.Now()}, d.isFocused(attentionID))
			changed = true
			if reason == model.Done {
				d.gitChangedLocked(target.SessionID)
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
