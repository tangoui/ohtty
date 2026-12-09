package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func (h *chatHost) composerState() *agent.ComposerState {
	if run, ok := h.run.(agent.ComposerRun); ok {
		return new(run.ComposerState())
	}
	return nil
}

func (h *chatHost) prepareComposer(ctx context.Context, request *ipc.ChatRequest) error {
	run, ok := h.run.(agent.ComposerRun)
	if !ok {
		if request.Composer == nil || *request.Composer == (agent.ComposerSelection{}) {
			return nil
		}
		return i18n.NewError("backend.chatSettingsUnsupported")
	}
	state := run.ComposerState()
	if request.Composer == nil {
		mode, exists := agent.ComposerOptionByID(state.Permissions, state.Current.Permission)
		bypass, canBypass := h.run.(interface{ BypassReady() bool })
		if !(canBypass && bypass.BypassReady()) && (!exists || !mode.Dangerous || state.Current.Permission == state.Default.Permission) {
			return nil
		}
		request.Composer = new(agent.ComposerSelection)
	}
	if option, ok := agent.ComposerOptionByID(state.Permissions, request.Composer.Permission); ok && option.Dangerous && !request.ComposerConfirmed {
		return i18n.NewError("backend.chatPermissionConfirm")
	}
	return run.PrepareComposer(ctx, *request.Composer)
}

func (d *Daemon) saveChatComposer(request ipc.ChatRequest) ipc.Result {
	if request.Composer == nil || !request.Composer.Valid() {
		return fail(ipc.ErrProtocol)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	current := next.Conversations[request.ConversationID]
	if !composerOwnerMatches(current, request) || current.ComposerRevision != request.ComposerRevision {
		return fail(i18n.NewError("backend.chatSettingsChangedSelect"))
	}
	if current.Composer.Permission != request.Composer.Permission {
		current.ComposerConfirmation = 0
	}
	if request.ComposerConfirmed && request.Composer.Permission != "" {
		current.ComposerConfirmation = current.Owner.Generation
	}
	current.Composer = *request.Composer
	current.ComposerRevision++
	next.Conversations[current.ID] = current
	next.RememberComposer(current.Key, current.Composer)
	if err := d.save(next); err != nil {
		return fail(err)
	}
	return ipc.Result{State: new(d.state.Clone())}
}

func composerOwnerMatches(current model.Conversation, request ipc.ChatRequest) bool {
	return current.ID != "" && current.Owner.Surface == "chat" && current.Owner.Generation == request.Generation && current.PendingHandoff.ID == ""
}

func composerSendSnapshot(current model.Conversation, request *ipc.ChatRequest) error {
	if request.Composer == nil {
		return nil
	}
	if current.ComposerRevision != request.ComposerRevision || current.Composer != *request.Composer {
		return i18n.NewError("backend.chatSettingsChangedSend")
	}
	request.ComposerConfirmed = current.ComposerConfirmation == current.Owner.Generation
	return nil
}

func confirmedClaudeBypass(current model.Conversation, request ipc.ChatRequest) bool {
	return composerOwnerMatches(current, request) && current.Key.AgentID == "claude" && current.Trusted &&
		request.Composer != nil && request.Composer.Permission == claude.BypassPermission &&
		current.Composer == *request.Composer && current.ComposerRevision == request.ComposerRevision &&
		current.ComposerConfirmation == current.Owner.Generation
}

func (d *Daemon) prepareClaudeBypass(current model.Conversation, request *ipc.ChatRequest) (model.Conversation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	result, err := callChatHost(ctx, d.profile, current.ID, current.Owner.Instance, ipc.Control{Op: "snapshot"})
	if err != nil {
		return current, err
	}
	if result.ChatHost == nil || result.ChatHost.Composer == nil {
		return current, i18n.NewError("backend.chatResumePermissionRefresh")
	}
	if result.ChatHost.ClaudeBypassReady {
		return current, nil
	}
	if result.ChatHost.NativeID != "" {
		if !agent.ValidSessionID(current.Key.AgentID, result.ChatHost.NativeID) {
			return current, i18n.NewError("backend.claudeResumeIDMissing")
		}
		if err := d.syncChatIdentity(current, *result.ChatHost); err != nil {
			return current, err
		}
		current = d.State().Conversations[current.ID]
	}
	release := ipc.Control{Op: "release", Chat: ipc.ChatRequest{
		Generation: current.Owner.Generation, NativeID: current.Key.NativeID, VerifyReleaseIdentity: true,
	}}
	if _, err := callChatHost(ctx, d.profile, current.ID, current.Owner.Instance, release); err != nil {
		return current, err
	}
	endpoint := ipc.ChatHostProfile(d.profile, current.ID)
	if !waitChatUnlock(ctx, filepath.Join(endpoint.Root, endpoint.Socket+".lock")) {
		return current, i18n.NewError("backend.claudeOriginalHostRunning")
	}
	result = d.wakeChatWithComposer(ipc.Control{Chat: *request}, true)
	if result.Error != "" {
		return current, errors.New(result.Error)
	}
	if result.ChatHost == nil || !result.ChatHost.ClaudeBypassReady || result.State == nil {
		return current, i18n.NewError("backend.claudePermissionChangeIncomplete")
	}
	current = result.State.Conversations[current.ID]
	request.Generation = current.Owner.Generation
	return current, nil
}
