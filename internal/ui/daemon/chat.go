package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func markChatClosed(state *model.State, tab *model.Tab) (model.Conversation, error) {
	if tab.Kind != model.ChatTab {
		return model.Conversation{}, nil
	}
	return closeChatConversation(state, tab.ConversationID, tab.ID, false)
}

func closePaneChat(state *model.State, pane model.Pane) (model.Conversation, error) {
	if !pane.ChatOpen {
		return model.Conversation{}, nil
	}
	return closeChatConversation(state, pane.ConversationID, pane.ID, true)
}

func closeChatConversation(state *model.State, id, attentionID string, closingPane bool) (model.Conversation, error) {
	current := state.Conversations[id]
	if current.PendingHandoff.ID != "" {
		return model.Conversation{}, i18n.NewError("backend.finishHandoffBeforeCloseChat")
	}
	if state.Attention.Forget(attentionID) {
		state.Attention.Revision++
	}
	if current.Owner.Surface != "chat" {
		return model.Conversation{}, nil
	}
	closed := current
	closed.Owner = model.ConversationOwner{Surface: "closed", Generation: current.Owner.Generation + 1}
	for i := range state.Sessions {
		if pane := handoffTerminalPane(&state.Sessions[i], current); pane != nil && (!closingPane || pane.ID != attentionID) {
			closed.Owner.Surface, closed.Owner.Instance = "terminal", pane.ID
			break
		}
	}
	state.Conversations[closed.ID] = closed
	return current, nil
}

func (d *Daemon) stopClosedChat(conversation model.Conversation) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = callChatHost(ctx, d.profile, conversation.ID, conversation.Owner.Instance, ipc.Control{Op: "stop"})
}

func (d *Daemon) stopChatOnShutdown(conversation model.Conversation) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = callChatHost(ctx, d.profile, conversation.ID, conversation.Owner.Instance, ipc.Control{Op: "stop"})
	endpoint := ipc.ChatHostProfile(d.profile, conversation.ID)
	_ = waitChatUnlock(ctx, filepath.Join(endpoint.Root, endpoint.Socket+".lock"))
}

func chatProjection(result ipc.Result, caps uint64) ipc.Result {
	if result.State != nil && caps&ipc.ChatV1 == 0 {
		result.State = new(result.State.WithoutChats())
	}
	return result
}

func (d *Daemon) broadcastStateLocked(state model.State, full ipc.Frame) {
	var legacy *ipc.Frame
	for peer, caps := range d.peers {
		if caps&ipc.ChatV1 != 0 || len(state.Conversations) == 0 {
			peer.Send(full)
		} else {
			if legacy == nil {
				legacy = new(ipc.Marshal(ipc.State, 0, 0, full.Sequence, state.WithoutChats()))
			}
			peer.Send(*legacy)
		}
	}
}

func protectHiddenChat(session *model.Session, request ipc.Control) error {
	if session == nil {
		return nil
	}
	isChatPane := func(pane model.Pane) bool { return pane.ChatOpen }
	if pane := session.Pane(request.PaneID); pane != nil && pane.ChatOpen && request.Op == "closePane" {
		return errors.New("a newer ohtty window is needed to manage this chat")
	}
	chatTab := func(id string) bool {
		tab := session.Tab(id)
		return tab != nil && (tab.Kind == model.ChatTab || slices.ContainsFunc(tab.Panes, isChatPane))
	}
	if request.Op == "closeSession" && slices.ContainsFunc(session.Tabs, func(tab model.Tab) bool {
		return tab.Kind == model.ChatTab || slices.ContainsFunc(tab.Panes, isChatPane)
	}) ||
		chatTab(request.TabID) || (request.Op == "moveTab" && chatTab(request.NodeID)) ||
		((request.Op == "moveTab" || request.Op == "transferTab" || request.Op == "closeTabs") && slices.ContainsFunc(request.IDs, chatTab)) ||
		((request.Op == "closeTabs" || request.Op == "closePane") && chatTab(request.NodeID)) {
		return errors.New("a newer ohtty window is needed to manage this chat")
	}
	return nil
}

func (d *Daemon) chatHistory(request ipc.ChatRequest) ipc.Result {
	d.mu.Lock()
	conversation, known := d.state.Conversations[request.ConversationID]
	language := d.state.Settings.Language
	d.mu.Unlock()
	if !known {
		return fail(errors.New("chat no longer exists"))
	}
	page, err := d.chatJournal.Read(conversation.ID, request.After, request.Limit)
	if err != nil {
		return fail(err)
	}
	for i := range page.Events {
		event := &page.Events[i]
		if event.Kind == "error" && strings.HasPrefix(event.ID, conversationLockErrorPrefix) {
			event.Text = i18n.T(language, conversationLockErrorKey)
		}
	}
	result := &ipc.ChatResult{Conversation: conversation, Events: page.Events, Cursor: page.Cursor, More: page.More}
	if conversation.Owner.Surface == "terminal" {
		history, err := readTerminalTranscript(conversation, request.TerminalAfter, request.Limit, language)
		if err != nil {
			result.TerminalProblem = i18n.ErrorText(language, err)
		} else {
			result.TerminalEvents, result.TerminalMore = history.Events, history.More
		}
	}
	return ipc.Result{Chat: result}
}

func (d *Daemon) saveChatDraft(request ipc.ChatRequest) ipc.Result {
	if len(request.Text)+len(request.Context) > 64<<10 {
		return fail(i18n.NewError("backend.chatDraftTooLong"))
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	conversation, exists := next.Conversations[request.ConversationID]
	if !exists {
		return fail(errors.New("chat no longer exists"))
	}
	if conversation.Draft == request.Text && conversation.DraftContext == request.Context {
		return ipc.Result{}
	}
	conversation.Draft = request.Text
	conversation.DraftContext = request.Context
	next.Conversations[conversation.ID] = conversation
	return fail(d.save(next))
}

// Closing the active terminal leaves its saved conversation available to the
// chat view. chatWake still waits for the retiring terminal's writer lock.
func markTerminalFormClosed(state *model.State, paneID string) error {
	for id, conversation := range state.Conversations {
		if conversation.Owner.Surface != "terminal" || conversation.Owner.Instance != paneID {
			continue
		}
		if conversation.PendingHandoff.ID != "" && conversation.PendingHandoff.Problem == "" {
			return i18n.NewError("backend.finishHandoffBeforeCloseTerminal")
		}
		surface := "closed"
		if conversation.Key.NativeID != "" {
			for _, session := range state.Sessions {
				if slices.ContainsFunc(session.Tabs, func(tab model.Tab) bool {
					return tab.Kind == model.ChatTab && tab.ConversationID == id
				}) {
					surface = "chat"
					break
				}
			}
		}
		conversation.Owner = model.ConversationOwner{Surface: surface, Generation: conversation.Owner.Generation + 1}
		conversation.PendingHandoff = model.Handoff{}
		state.Conversations[id] = conversation
	}
	return nil
}
