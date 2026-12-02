package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/agent/acp"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

func (d *Daemon) reconcileChatHandoffs() {
	for _, conversation := range d.State().Conversations {
		if conversation.PendingHandoff.ID == "" {
			continue
		}
		switch conversation.PendingHandoff.Stage {
		case "starting":
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			result, err := callChatHost(ctx, d.profile, conversation.ID, conversation.Owner.Instance, ipc.Control{Op: "snapshot"})
			cancel()
			if err == nil && result.ChatHost != nil {
				d.finishChatHandoff(conversation, "", "")
			} else {
				d.finishChatHandoff(conversation, "ownership-unknown", "重启后尚未确认目标进程")
			}
		case "releasing":
			d.finishChatHandoff(conversation, "ownership-unknown", "重启前的退出状态待确认")
		}
	}
}

func detachedChatProcess(endpoint ipc.Profile, instance string) bool {
	var snapshot ipc.ChatHostSnapshot
	return readHostJSON(hostCredentialPath(endpoint)+".state", &snapshot) == nil &&
		snapshot.Instance == instance && snapshot.ProcessKey != "" && processKey(snapshot.PID) == snapshot.ProcessKey
}

func (d *Daemon) wakeChat(request ipc.Control) ipc.Result {
	return d.wakeChatWithComposer(request, false)
}

func (d *Daemon) wakeChatWithComposer(request ipc.Control, restartForBypass bool) ipc.Result {
	if !d.hosted {
		return fail(ipc.ErrProtocol)
	}
	d.mu.Lock()
	conversation, exists := d.state.Conversations[request.Chat.ConversationID]
	d.mu.Unlock()
	confirmTrust := exists && agent.ChatNeedsTrust(conversation.Key.AgentID) && conversation.Key.NativeID == "" && !conversation.Trusted && request.Chat.Trusted
	retryNew := conversation.ChatAuthRequired && conversation.Key.NativeID == "" && conversation.Trusted
	if !exists || conversation.Owner.Surface != "chat" || conversation.Owner.Generation != request.Chat.Generation ||
		!confirmTrust && !retryNew && !agent.ValidSessionID(conversation.Key.AgentID, conversation.Key.NativeID) && !(restartForBypass && conversation.Key.NativeID == "") {
		return fail(errors.New("对话缺少可验证的恢复身份"))
	}
	profileID, err := chatIdentity(conversation.Key.AgentID)
	if err != nil || profileID != conversation.Key.ProfileID {
		return fail(errors.New("厂商登录目录已变化，请使用原账号恢复"))
	}
	lock := ""
	if conversation.Key.NativeID != "" {
		lock, err = chatWriterLock(conversation.Key)
		if err != nil {
			return fail(err)
		}
	}
	endpoint := ipc.ChatHostProfile(d.profile, conversation.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if exists, err := callChatHost(ctx, d.profile, conversation.ID, conversation.Owner.Instance, ipc.Control{Op: "snapshot"}); err == nil && exists.ChatHost != nil {
		return exists
	}
	if conversation.Key.NativeID != "" {
		if err := requireCodexRollout(conversation.Key); err != nil {
			return fail(err)
		}
	}
	if !waitChatUnlock(ctx, filepath.Join(endpoint.Root, endpoint.Socket+".lock")) ||
		lock != "" && !waitChatUnlock(ctx, lock) || detachedChatProcess(endpoint, conversation.Owner.Instance) {
		return fail(errors.New("原进程仍然存在或归属待确认"))
	}
	command, err := d.chatCommand(conversation.Key.AgentID, conversation.CWD, conversation.Key.NativeID, conversation.Trusted || confirmTrust)
	if err != nil {
		return fail(err)
	}
	d.mu.Lock()
	next := d.state.Clone()
	entry := next.Conversations[conversation.ID]
	if restartForBypass && !confirmedClaudeBypass(entry, request.Chat) {
		d.mu.Unlock()
		return fail(errors.New("Claude 权限选择已变化"))
	}
	command.ClaudeAllowBypass = restartForBypass
	if entry.Owner != conversation.Owner || entry.PendingHandoff != conversation.PendingHandoff {
		d.mu.Unlock()
		return fail(errors.New("对话归属已变化"))
	}
	entry.Owner.Instance = rand.Text()
	entry.Owner.Generation++
	if restartForBypass {
		entry.ComposerConfirmation = entry.Owner.Generation
	}
	entry.PendingHandoff = model.Handoff{ID: rand.Text(), Target: "chat", Stage: "starting"}
	next.Conversations[entry.ID] = entry
	err = d.save(next)
	d.mu.Unlock()
	if err != nil {
		return fail(err)
	}
	config := chatHostConfig{ConversationID: entry.ID, Instance: entry.Owner.Instance, Generation: entry.Owner.Generation,
		Token: rand.Text(), Start: command, WriterLock: lock, Key: entry.Key}
	snapshot, err := launchChatHost(d.profile, config)
	if errors.Is(err, acp.ErrAuthenticationRequired) {
		entry.Trusted = entry.Trusted || confirmTrust
		if err := d.recordChatAuthenticationRequired(entry); err != nil {
			return fail(err)
		}
		return ipc.Result{State: new(d.State())}
	}
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		err = codexOperationError(err)
		d.finishChatHandoff(entry, "target-failed", err.Error())
		return fail(err)
	}
	d.setChatSharedServer(entry, snapshot.SharedServer)
	d.syncChatIdentity(entry, snapshot)
	d.finishChatHandoff(entry, "", "")
	if confirmTrust {
		d.mu.Lock()
		next := d.state.Clone()
		current := next.Conversations[entry.ID]
		if current.Owner == entry.Owner {
			current.Trusted = true
			next.Conversations[entry.ID] = current
			_ = d.save(next)
		}
		d.mu.Unlock()
	}
	return ipc.Result{State: new(d.State()), ChatHost: &snapshot}
}

func (d *Daemon) recordChatAuthenticationRequired(conversation model.Conversation) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	entry := next.Conversations[conversation.ID]
	if entry.Owner != conversation.Owner || entry.PendingHandoff != conversation.PendingHandoff {
		return errors.New("对话归属已变化")
	}
	entry.Trusted = conversation.Trusted
	entry.ChatAuthRequired = true
	entry.PendingHandoff = model.Handoff{}
	next.Conversations[entry.ID] = entry
	return d.save(next)
}
