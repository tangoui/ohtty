package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func (d *Daemon) forkTerminal(request ipc.Control) ipc.Result {
	if !d.hosted {
		return fail(ipc.ErrProtocol)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	session := next.Session(request.SessionID)
	if session == nil || session.HostID != "local" {
		return fail(i18n.NewError("backend.localAIForkRequired"))
	}
	var key model.ConversationKey
	var parentID, cwd string
	var pane *model.Pane
	if request.Chat.ConversationID != "" {
		conversation, found := next.Conversations[request.Chat.ConversationID]
		tab := session.Tab(request.TabID)
		if !found || conversation.Owner.Generation != request.Chat.Generation || conversation.PendingHandoff.ID != "" ||
			tab == nil || tab.ConversationID != conversation.ID {
			return fail(i18n.NewError("backend.sourceChatChanged"))
		}
		key, parentID, cwd = conversation.Key, conversation.ID, conversation.CWD
		if conversation.Owner.Surface == "terminal" {
			pane = session.Pane(conversation.Owner.Instance)
		}
	} else {
		pane = session.Pane(request.PaneID)
		source := session.TabForPane(request.PaneID)
		if pane == nil || source == nil || source.Kind != model.TerminalTab ||
			request.TabID != "" && source.ID != request.TabID {
			return fail(i18n.NewError("backend.sourceTerminalClosed"))
		}
		var err error
		key, err = terminalConversationIdentity(*pane)
		if err != nil {
			return fail(err)
		}
		cwd = pane.AgentDirectory
		if cwd == "" {
			cwd = pane.CurrentDir
		}
		if cwd == "" {
			cwd = session.Dir
		}
		parentID = pane.ConversationID
		if key.NativeID == "" && key.AgentID != "codex" {
			root, err := chatProviderRoot(key.AgentID)
			if err == nil {
				key.NativeID = terminalTranscriptID(*pane, terminalChatCandidates(root, key.AgentID, cwd))
			}
		}
	}
	profile, err := chatIdentity(key.AgentID)
	if err != nil || profile != key.ProfileID {
		return fail(i18n.NewError("backend.sourceCLILoginMismatch"))
	}
	if key.AgentID == "codex" {
		if pane == nil {
			if err := requireCodexRollout(key); err != nil {
				return fail(err)
			}
		} else {
			id, recent, err := d.resolveCodexTerminalFor(*pane, key, cwd, request.Chat.NativeID, next.Settings.Language)
			if err != nil {
				return fail(err)
			}
			key.NativeID = id
			changed, err := updateCodexTerminalIdentity(&next, pane, key)
			if err != nil {
				return fail(err)
			}
			if changed {
				if err := d.save(next); err != nil {
					return fail(err)
				}
				next = d.state.Clone()
				session = next.Session(request.SessionID)
			}
			if id == "" {
				return ipc.Result{State: new(next), ChatHandoffProblem: i18n.T(next.Settings.Language, codexIdentityProblemKey), ChatCandidates: recent}
			}
		}
	}
	args := agent.SessionForkArgs(key.AgentID, key.NativeID)
	if len(args) == 0 && (key.AgentID != "opencode" || !agent.ValidSessionID(key.AgentID, key.NativeID)) {
		return fail(i18n.NewError("backend.forkableIDMissing"))
	}
	if key.AgentID == "claude" {
		file, err := openConversationTranscript(model.Conversation{Key: key, CWD: cwd})
		if err != nil {
			return fail(i18n.NewError("backend.sourceChatNotSaved"))
		}
		_ = file.Close()
	}
	command := model.Command{Kind: model.AgentTool, AgentName: key.AgentID}
	options, title, err := commandOptionsWithPath(cwd, command, next.Settings.AgentPaths[key.AgentID])
	if err != nil {
		return fail(err)
	}
	childNative := ""
	if key.AgentID == "opencode" || key.AgentID == "codex" {
		childNative, err = d.forkStoredSession(key.AgentID, cwd, key.NativeID)
		if err != nil {
			if key.AgentID == "codex" {
				err = codexOperationError(err)
				if pane != nil && errors.Is(err, errCodexRolloutMissing) {
					// The rollout may have disappeared after preflight.
					_, recent, _ := d.resolveCodexTerminalFor(*pane, key, cwd, "", next.Settings.Language)
					return ipc.Result{State: new(next), ChatHandoffProblem: i18n.ErrorText(next.Settings.Language, err), ChatCandidates: recent}
				}
			}
			return fail(err)
		}
		options.Args = append(options.Args, agent.SessionResumeArgs(key.AgentID, childNative)...)
	} else {
		options.Args = append(options.Args, args...)
	}
	if key.AgentID == "claude" {
		childNative = newClaudeSessionID()
		options.Args = append(options.Args, "--session-id", childNative)
	}
	child, term, err := d.startPreparedAgentPane(session.ID, command, "", childNative, session.Name,
		false, "", options, title, request.TerminalPalette, false, true)
	if err != nil {
		return fail(err)
	}
	child.ForkedFrom = key.NativeID
	child.ConversationID = rand.Text()
	childKey := key
	childKey.NativeID = childNative
	if next.Conversations == nil {
		next.Conversations = make(map[string]model.Conversation)
	}
	next.Conversations[child.ConversationID] = model.Conversation{ID: child.ConversationID, Key: childKey, CWD: cwd,
		ParentID: parentID, Composer: next.InitialComposer(childKey, parentID),
		Owner: model.ConversationOwner{Surface: "terminal", Instance: child.ID, Generation: 1}}
	tab := model.Tab{ID: rand.Text(), Kind: model.TerminalTab, Name: i18n.T(next.Settings.Language, "backend.forkedTabTitle", "title", title),
		Root: &model.Node{PaneID: child.ID}, Panes: []model.Pane{child}}
	session.Tabs = append(session.Tabs, tab)
	session.SelectTab(tab.ID)
	if err := d.save(next); err != nil {
		term.retire()
		return fail(err)
	}
	d.trackTerminal(term)
	return ipc.Result{SessionID: session.ID, TabID: tab.ID, PaneID: child.ID, State: new(d.state.Clone())}
}

func (d *Daemon) forkStoredSession(provider agent.ID, cwd, parent string) (string, error) {
	request, err := d.chatCommand(provider, cwd, "", true)
	if err != nil {
		return "", err
	}
	request.ForkExact = parent
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	run, err := chatAdapter(provider).Open(ctx, request)
	if err != nil {
		return "", err
	}
	defer run.Release(ctx)
	for {
		select {
		case event, open := <-run.Events():
			if !open {
				return "", i18n.NewError("backend.vendorForkIDMissing")
			}
			if event.Kind == "session" && event.Text != parent && agent.ValidSessionID(provider, event.Text) {
				return event.Text, nil
			}
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}
