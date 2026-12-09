package daemon

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func (d *Daemon) forkChat(request ipc.Control) ipc.Result {
	if !d.hosted {
		return fail(ipc.ErrProtocol)
	}
	d.mu.Lock()
	conversation, known := d.state.Conversations[request.Chat.ConversationID]
	target := chatTarget(d.state, conversation.ID)
	valid := target.SessionID == request.SessionID && target.TabID != ""
	d.mu.Unlock()
	if !known || !valid || conversation.Owner.Generation != request.Chat.Generation || conversation.PendingHandoff.ID != "" {
		return fail(i18n.NewError("backend.chatStateChanged"))
	}
	key := conversation.Key
	key.NativeID = ""
	if conversation.Key.AgentID == "codex" && conversation.Owner.Surface == "chat" && conversation.Key.NativeID != "" && !request.Chat.ContextOnly {
		if err := requireCodexRollout(conversation.Key); err != nil {
			return fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
		defer cancel()
		result, err := callChatHost(ctx, d.profile, conversation.ID, conversation.Owner.Instance, ipc.Control{Op: "fork", Chat: request.Chat})
		if err != nil {
			return fail(codexOperationError(err))
		}
		if result.ChatHost == nil || !validAgentID(result.ChatHost.NativeID) || result.ChatHost.NativeID == conversation.Key.NativeID {
			return fail(i18n.NewError("backend.forkResultInvalid"))
		}
		key.NativeID = result.ChatHost.NativeID
	}
	command, err := d.chatCommand(key.AgentID, conversation.CWD, key.NativeID, conversation.Trusted)
	if err != nil {
		return fail(err)
	}
	return d.openChat(request.SessionID, conversation.CWD, key, command, conversation.ID, ipc.ChatRequest{})
}
