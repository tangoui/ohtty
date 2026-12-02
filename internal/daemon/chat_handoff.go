package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/agent/acp"
	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

func chatWriterLock(key model.ConversationKey) (string, error) {
	if key.NativeID == "" {
		return "", errors.New("chat has no saved provider identity")
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	legacy := filepath.Join(dir, "ohssh", "conversation-locks")
	dir = filepath.Join(dir, "ohtty", "conversation-locks")
	if info, err := os.Stat(legacy); err == nil && info.IsDir() {
		// Keep sharing the writer locks held by pre-rename hosts.
		dir = legacy
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%s", key.AgentID, key.HostID, key.ProfileID, key.NativeID))
	return filepath.Join(dir, fmt.Sprintf("%x.lock", sum)), nil
}

func handoffPaneIdentity(pane model.Pane) (model.ConversationKey, error) {
	if !terminalWriterReleased(pane) {
		return model.ConversationKey{}, i18n.NewError("backend.exitAgentBeforeContinue")
	}
	return terminalConversationIdentity(pane)
}

func terminalWriterReleased(pane model.Pane) bool {
	return pane.Status == model.Exited || pane.Command.Kind == model.Shell && !pane.AgentStartedAt.IsZero() &&
		!pane.AgentStoppedAt.Before(pane.AgentStartedAt)
}

func terminalConversationIdentity(pane model.Pane) (model.ConversationKey, error) {
	kind := pane.Agent
	if kind == "" {
		kind = pane.Command.AgentKind()
	}
	id := agent.SessionProvider(agent.ID(kind))
	if chatAdapter(id) == nil || id != "codex" && pane.AgentID != "" && !agent.ValidSessionID(id, pane.AgentID) {
		return model.ConversationKey{}, i18n.NewError("backend.vendorChatIDUnconfirmed")
	}
	profile, err := chatIdentity(id)
	if err == nil && pane.AgentProfile != "" && pane.AgentProfile != profile {
		return model.ConversationKey{}, i18n.NewError("backend.terminalCLILoginMismatch")
	}
	return model.ConversationKey{AgentID: id, HostID: "local", ProfileID: profile, NativeID: pane.AgentID}, err
}

func liveTerminalWriter(state model.State, key model.ConversationKey, except string) bool {
	for _, session := range state.Sessions {
		if session.HostID != key.HostID {
			continue
		}
		for _, pane := range session.AllPanes() {
			kind := pane.Agent
			if kind == "" {
				kind = pane.Command.AgentKind()
			}
			if pane.ID != except && pane.Status == model.Running && !terminalWriterReleased(pane) && agent.ID(kind) == key.AgentID &&
				pane.AgentID == key.NativeID && (pane.AgentProfile == "" || pane.AgentProfile == key.ProfileID) {
				return true
			}
		}
	}
	return false
}

func (d *Daemon) terminalToChat(request ipc.Control) ipc.Result {
	if !d.hosted {
		return fail(ipc.ErrProtocol)
	}
	d.mu.Lock()
	session := d.state.Session(request.SessionID)
	source := session.TabForPane(request.PaneID)
	if source == nil || source.Kind == model.SSHTab {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.localAgentPaneRequired"))
	}
	pane := *session.Pane(request.PaneID)
	targetID := request.Chat.ConversationID
	if targetID == "" && request.Chat.Takeover {
		targetID = pane.ConversationID
	}
	targetConversation := d.state.Conversations[targetID]
	cwd := session.Dir
	if filepath.IsAbs(pane.AgentDirectory) {
		cwd = pane.AgentDirectory
	} else if _, err := sessionDirectory(pane.CurrentDir); err == nil && !pane.CurrentDirRemote {
		cwd = pane.CurrentDir
	}
	d.mu.Unlock()
	key, err := terminalConversationIdentity(pane)
	if err != nil {
		return fail(err)
	}
	if pane.Status != model.Running && pane.Status != model.Exited {
		return fail(i18n.NewError("backend.terminalPaneCannotResume"))
	}
	if targetID != "" && targetConversation.Owner.Surface == "chat" && terminalWriterReleased(pane) && pane.ConversationID == targetID {
		return d.showTerminalChat(request.SessionID, cwd, pane, targetConversation.Key, true, targetConversation)
	}
	if targetID != "" {
		targetKey := targetConversation.Key
		if targetConversation.Owner.Surface != "terminal" || targetConversation.Owner.Instance != pane.ID ||
			targetKey.AgentID != key.AgentID || targetKey.ProfileID != key.ProfileID ||
			request.Chat.Generation != 0 && request.Chat.Generation != targetConversation.Owner.Generation ||
			targetKey.AgentID != "codex" && targetKey.NativeID != "" && !agent.ValidSessionID(targetKey.AgentID, targetKey.NativeID) {
			return fail(i18n.NewError("backend.sourceTerminalLostChat"))
		}
		if targetKey.NativeID != "" {
			key.NativeID = targetKey.NativeID
		}
		cwd = targetConversation.CWD
	}
	if request.Chat.Takeover && d.terminalAuthenticationScreen(request.SessionID, pane, key) {
		result := d.showTerminalChat(request.SessionID, cwd, pane, key, false, targetConversation)
		result.ChatAuthRequired = result.Error == ""
		return result
	}
	var candidates []ipc.ChatCandidate
	if key.AgentID == "codex" {
		key.NativeID, candidates, err = d.resolveCodexTerminalFor(pane, key, cwd, request.Chat.NativeID, d.language())
		if err != nil {
			return fail(err)
		}
		if key.NativeID != pane.AgentID || targetConversation.ID != "" && targetConversation.Key != key {
			d.mu.Lock()
			next := d.state.Clone()
			current := next.Session(request.SessionID).Pane(pane.ID)
			if current == nil || *current != pane || targetID != "" && next.Conversations[targetID].Owner != targetConversation.Owner {
				d.mu.Unlock()
				return fail(i18n.NewError("backend.sourceTerminalChangedRetry"))
			}
			changed, saveErr := updateCodexTerminalIdentity(&next, current, key)
			if saveErr == nil && changed {
				saveErr = d.save(next)
			}
			if saveErr == nil {
				pane = *current
				targetConversation = next.Conversations[targetID]
			}
			d.mu.Unlock()
			if saveErr != nil {
				return fail(saveErr)
			}
		}
	} else if key.NativeID == "" || request.Chat.NativeID != "" {
		root, err := chatProviderRoot(key.AgentID)
		if err != nil {
			return fail(err)
		}
		available := terminalChatCandidates(root, key.AgentID, cwd)
		if key.AgentID == "opencode" && request.Chat.Trusted {
			available = d.openCodeTerminalCandidates(cwd)
		} else if key.AgentID == "goose" && request.Chat.Trusted {
			available = d.gooseTerminalCandidates(cwd)
		}
		if request.Chat.NativeID != "" {
			if !slices.ContainsFunc(available, func(candidate terminalChatCandidate) bool { return candidate.ID == request.Chat.NativeID }) {
				return fail(i18n.NewError("backend.chatDirectoryMismatch"))
			}
			key.NativeID = request.Chat.NativeID
		} else {
			key.NativeID = terminalTranscriptID(pane, available)
			language := d.language()
			for _, candidate := range available[:min(len(available), 6)] {
				candidates = append(candidates, candidate.forLanguage(language))
			}
		}
	}
	needsTrust := agent.ChatNeedsTrust(key.AgentID) && !request.Chat.Trusted
	if request.Chat.Takeover {
		return d.takeOverTerminalChat(request, pane, cwd, key, candidates, needsTrust, targetConversation)
	}
	if key.NativeID == "" || !terminalWriterReleased(pane) || needsTrust && request.Chat.DeferTrust {
		result := d.showTerminalChat(request.SessionID, cwd, pane, key, true, targetConversation)
		result.ChatCandidates = candidates
		if key.AgentID == "codex" && key.NativeID == "" {
			result.ChatHandoffProblem = i18n.T(d.language(), codexIdentityProblemKey)
		}
		return result
	}
	if agent.ChatNeedsTrust(key.AgentID) && !request.Chat.Trusted {
		return fail(i18n.NewError("backend.confirmWorkingDirToResume"))
	}
	command, err := d.chatCommand(key.AgentID, cwd, key.NativeID, request.Chat.Trusted)
	if err != nil {
		return fail(err)
	}
	lock, err := chatWriterLock(key)
	if err != nil {
		return fail(err)
	}
	// The PTY host emits the exit record before it finishes draining output.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !waitChatUnlock(ctx, lock) {
		return fail(i18n.NewError("backend.otherProcessOwnsChat"))
	}
	title := targetConversation.Title
	if title == "" {
		if history, readErr := readTerminalTranscript(model.Conversation{Key: key, CWD: cwd}, 0, 0, d.language()); readErr == nil {
			title = model.ChatHistoryTitle(history.Events)
		}
	}
	d.mu.Lock()
	next := d.state.Clone()
	session = next.Session(request.SessionID)
	if session == nil || !sameHandoffSource(session.Pane(pane.ID), pane, key) {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.sourceTerminalChanged"))
	}
	if targetID != "" && next.Conversations[targetID].Owner != targetConversation.Owner {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.chatOwnershipChangedRetry"))
	}
	if liveTerminalWriter(next, key, pane.ID) {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.otherTerminalMustExitAgent"))
	}
	session.Pane(pane.ID).RecoveryPaused = pane.Command.Kind != model.Shell
	session.Pane(pane.ID).AgentID = key.NativeID
	session.Pane(pane.ID).AgentProfile = key.ProfileID
	existing, target := findChatTarget(next, key)
	if existing.Owner.Surface == "chat" {
		d.mu.Unlock()
		return d.showTerminalChat(request.SessionID, cwd, pane, key, true, targetConversation)
	}
	if existing.PendingHandoff.ID != "" || existing.Owner.Surface == "terminal" && existing.Owner.Instance != pane.ID {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.chatInUseElsewhere"))
	}
	requestID := request.Chat.ClientID
	if requestID == "" {
		requestID = rand.Text()
	}
	if existing.ID == "" {
		existing, target = unresolvedChatTarget(next, pane.ID)
		if existing.ID == "" {
			existing = model.Conversation{ID: rand.Text(), CWD: cwd}
		}
		existing.Key = key
	}
	if existing.Title == "" {
		existing.Title = title
	}
	session.Pane(pane.ID).ConversationID = existing.ID
	existing.Trusted = existing.Trusted || command.Trusted
	target, err = bindTerminalChat(&next, session, pane.ID, existing.ID, target)
	if err != nil {
		d.mu.Unlock()
		return fail(err)
	}
	existing.Owner = model.ConversationOwner{Surface: "chat", Instance: rand.Text(), Generation: existing.Owner.Generation + 1}
	existing.PendingHandoff = model.Handoff{ID: requestID, SourcePane: pane.ID, Target: "chat", Stage: "starting"}
	if next.Conversations == nil {
		next.Conversations = make(map[string]model.Conversation)
	}
	next.Conversations[existing.ID] = existing
	next.Session(target.SessionID).SelectTab(target.TabID)
	err = d.save(next)
	d.mu.Unlock()
	if err != nil {
		return fail(err)
	}
	config := chatHostConfig{ConversationID: existing.ID, Instance: existing.Owner.Instance, Generation: existing.Owner.Generation, Token: rand.Text(), Start: command, WriterLock: lock}
	snapshot, err := launchChatHost(d.profile, config, d.language())
	if err != nil {
		return d.returnChatToSource(existing, target, pane.ID, codexOperationError(err))
	}
	d.setChatSharedServer(existing, snapshot.SharedServer)
	d.finishChatHandoff(existing, "", "")
	target.State, target.ChatHost = new(d.State()), &snapshot
	return target
}

func (d *Daemon) takeOverTerminalChat(request ipc.Control, pane model.Pane, cwd string, key model.ConversationKey, candidates []ipc.ChatCandidate, needsTrust bool, expected model.Conversation) ipc.Result {
	result := d.showTerminalChat(request.SessionID, cwd, pane, key, false, expected)
	if result.Error != "" {
		return result
	}
	target := result.State.Session(result.SessionID).Tab(result.TabID)
	conversationID := target.ConversationID
	if pane := result.State.Session(result.SessionID).Pane(result.PaneID); pane != nil {
		conversationID = pane.ConversationID
	}
	conversation := result.State.Conversations[conversationID]
	if conversation.Owner.Surface == "chat" {
		return result
	}
	if conversation.Owner.Instance != pane.ID {
		return fail(i18n.NewError("backend.otherTerminalOwnsChat"))
	}
	result.ChatCandidates = candidates
	language := result.State.Settings.Language
	switch {
	case key.AgentID == "codex" && key.NativeID == "":
		result.ChatHandoffProblem = i18n.T(language, codexIdentityProblemKey)
	case needsTrust:
		result.ChatHandoffProblem = i18n.T(language, "backend.chatTrustDirectory")
	case key.NativeID == "":
		result.ChatHandoffProblem = i18n.T(language, "backend.chatResumeIDMissing")
	case !terminalWriterReleased(pane):
		pane = *result.State.Session(request.SessionID).Pane(request.PaneID)
		if err := d.releaseTerminalAgent(request.SessionID, pane, conversation); err != nil {
			if errors.Is(err, acp.ErrAuthenticationRequired) {
				result.ChatAuthRequired = true
			} else {
				result.ChatHandoffProblem = i18n.ErrorText(language, err)
			}
			result.State = new(d.State())
		}
	}
	if result.ChatAuthRequired || result.ChatHandoffProblem != "" {
		return result
	}
	request.Chat.Takeover = false
	request.Chat.NativeID = ""
	request.Chat.ConversationID = conversation.ID
	request.Chat.Generation = conversation.Owner.Generation
	resumed := d.terminalToChat(request)
	if resumed.Error != "" {
		result.ChatHandoffProblem = resumed.Error
		if i18n.Resolve(language) == i18n.English && resumed.ErrorEnglish != "" {
			result.ChatHandoffProblem = resumed.ErrorEnglish
		}
		result.State = new(d.State())
		return result
	}
	return resumed
}

func (d *Daemon) setChatSharedServer(conversation model.Conversation, shared bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	current := next.Conversations[conversation.ID]
	if current.Owner == conversation.Owner && current.CodexShared != shared {
		current.CodexShared = shared
		next.Conversations[current.ID] = current
		_ = d.save(next)
	}
}

const codexReopenProblem = "chat.codexReopenProblem"

func (d *Daemon) returnChatToSource(conversation model.Conversation, target ipc.Result, paneID string, problem error) ipc.Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	current, ok := next.Conversations[conversation.ID]
	if !ok || current.Owner != conversation.Owner || current.PendingHandoff.ID != conversation.PendingHandoff.ID {
		return fail(problem)
	}
	current.Owner = model.ConversationOwner{Surface: "terminal", Instance: paneID, Generation: current.Owner.Generation + 1}
	raw := problem.Error()
	message := i18n.ErrorText(next.Settings.Language, problem)
	current.ChatAuthRequired = errors.Is(problem, acp.ErrAuthenticationRequired)
	if current.ChatAuthRequired {
		message = ""
	}
	if strings.Contains(raw, "active writer") {
		current.CodexShared = true
		message = codexReopenProblem
	}
	current.PendingHandoff = model.Handoff{Problem: message}
	next.Conversations[current.ID] = current
	if err := d.save(next); err != nil {
		return fail(errors.Join(problem, err))
	}
	target.State = new(d.state.Clone())
	return target
}

// chatTarget locates either the chat tab or the terminal tab and its embedded chat pane.
func chatTarget(state model.State, id string) ipc.Result {
	for _, session := range state.Sessions {
		for _, tab := range session.Tabs {
			if tab.Kind == model.ChatTab && tab.ConversationID == id {
				return ipc.Result{SessionID: session.ID, TabID: tab.ID}
			}
			for _, pane := range tab.Panes {
				if pane.ChatOpen && pane.ConversationID == id {
					return ipc.Result{SessionID: session.ID, TabID: tab.ID, PaneID: pane.ID}
				}
			}
		}
	}
	return ipc.Result{}
}

func findChatTarget(state model.State, key model.ConversationKey) (model.Conversation, ipc.Result) {
	if key.NativeID != "" {
		for _, conversation := range state.Conversations {
			if conversation.Key == key {
				return conversation, chatTarget(state, conversation.ID)
			}
		}
	}
	return model.Conversation{}, ipc.Result{}
}

func unresolvedChatTarget(state model.State, paneID string) (model.Conversation, ipc.Result) {
	for _, current := range state.Conversations {
		if current.Key.NativeID == "" && current.Owner.Surface == "terminal" && current.Owner.Instance == paneID {
			return current, chatTarget(state, current.ID)
		}
	}
	return model.Conversation{}, ipc.Result{}
}

func bindTerminalChat(state *model.State, session *model.Session, paneID, conversationID string, target ipc.Result) (ipc.Result, error) {
	source := session.TabForPane(paneID)
	if len(source.Panes) > 1 || target.PaneID == paneID {
		if target.TabID != "" && target.PaneID != paneID {
			if target.SessionID != session.ID || target.PaneID != "" {
				return ipc.Result{}, i18n.NewError("backend.chatOpenedElsewhere")
			}
			if _, err := session.CloseTab(target.TabID); err != nil {
				return ipc.Result{}, err
			}
			if state.Attention.Forget(target.TabID) {
				state.Attention.Revision++
			}
			source = session.TabForPane(paneID)
		}
		session.Pane(paneID).ChatOpen = true
		return ipc.Result{SessionID: session.ID, TabID: source.ID, PaneID: paneID}, nil
	}
	if target.TabID == "" {
		target = ipc.Result{SessionID: session.ID, TabID: rand.Text()}
		session.Tabs = append(session.Tabs, model.Tab{ID: target.TabID, Kind: model.ChatTab, ConversationID: conversationID})
	}
	return target, nil
}

func sameHandoffSource(current *model.Pane, snapshot model.Pane, key model.ConversationKey) bool {
	if current == nil || current.AgentStartedAt != snapshot.AgentStartedAt ||
		terminalWriterReleased(*current) != terminalWriterReleased(snapshot) {
		return false
	}
	identity, err := terminalConversationIdentity(*current)
	return err == nil && identity.AgentID == key.AgentID && identity.ProfileID == key.ProfileID &&
		(identity.NativeID == snapshot.AgentID || identity.NativeID == key.NativeID)
}

// showTerminalChat associates a chat tab with the source without transferring ownership.
func (d *Daemon) showTerminalChat(sessionID, cwd string, pane model.Pane, key model.ConversationKey, selectTab bool, expected model.Conversation) ipc.Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	session := next.Session(sessionID)
	if session == nil || !sameHandoffSource(session.Pane(pane.ID), pane, key) {
		return fail(i18n.NewError("backend.sourceTerminalChangedRetry"))
	}
	if expected.ID != "" && next.Conversations[expected.ID].Owner != expected.Owner {
		return fail(i18n.NewError("backend.chatOwnershipChangedRetry"))
	}
	conversation, target := findChatTarget(next, key)
	if conversation.ID == "" {
		conversation, target = unresolvedChatTarget(next, pane.ID)
		if conversation.ID == "" {
			conversation = model.Conversation{ID: rand.Text(), CWD: cwd}
		}
		conversation.Key = key
	}
	if conversation.Owner.Surface == "terminal" && conversation.Owner.Instance != pane.ID {
		return fail(i18n.NewError("backend.otherTerminalOwnsChat"))
	}
	if conversation.PendingHandoff.ID != "" {
		return fail(i18n.NewError("backend.chatHandoffRetry"))
	}
	if conversation.Owner.Surface == "chat" && pane.ConversationID != conversation.ID {
		if target.TabID != "" && len(session.TabForPane(pane.ID).Panes) == 1 {
			target.State = new(next)
			return target
		}
		return fail(i18n.NewError("backend.chatInUseElsewhere"))
	}
	if target.TabID != "" && len(session.TabForPane(pane.ID).Panes) == 1 && target.PaneID == "" && key.NativeID != "" {
		target.State = new(next)
		return target
	}
	if conversation.Owner.Surface != "chat" && (conversation.Owner.Surface != "terminal" || conversation.Owner.Instance != pane.ID) {
		conversation.Owner = model.ConversationOwner{Surface: "terminal", Instance: pane.ID, Generation: conversation.Owner.Generation + 1}
	}
	if next.Conversations == nil {
		next.Conversations = make(map[string]model.Conversation)
	}
	next.Conversations[conversation.ID] = conversation
	source := session.Pane(pane.ID)
	source.ConversationID = conversation.ID
	source.AgentID = key.NativeID
	source.AgentProfile = key.ProfileID
	target, err := bindTerminalChat(&next, session, pane.ID, conversation.ID, target)
	if err != nil {
		return fail(err)
	}
	if selectTab || target.PaneID != "" {
		next.Session(target.SessionID).SelectTab(target.TabID)
	}
	if err := d.save(next); err != nil {
		return fail(err)
	}
	target.State = new(d.state.Clone())
	return target
}

func (d *Daemon) finishChatHandoff(conversation model.Conversation, stage, problem string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	entry, ok := next.Conversations[conversation.ID]
	if !ok || entry.Owner != conversation.Owner || entry.PendingHandoff.ID != conversation.PendingHandoff.ID {
		return
	}
	if stage == "" {
		entry.PendingHandoff = model.Handoff{}
		entry.ChatAuthRequired = false
	} else {
		entry.PendingHandoff.Stage, entry.PendingHandoff.Problem = stage, problem
	}
	next.Conversations[entry.ID] = entry
	_ = d.save(next)
}

func (d *Daemon) chatToTerminal(request ipc.Control) ipc.Result {
	if !d.hosted {
		return fail(ipc.ErrProtocol)
	}
	d.mu.Lock()
	next := d.state.Clone()
	conversation, exists := next.Conversations[request.Chat.ConversationID]
	session := next.Session(request.SessionID)
	target := chatTarget(next, conversation.ID)
	if !exists || session == nil || target.SessionID != session.ID || target.TabID != request.TabID ||
		target.PaneID != request.Chat.PaneID || conversation.Owner.Generation != request.Chat.Generation {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.chatOwnershipChanged"))
	}
	if target.PaneID != "" && conversation.Owner.Surface == "terminal" && conversation.Owner.Instance == target.PaneID {
		session.Pane(target.PaneID).ChatOpen = false
		err := d.save(next)
		d.mu.Unlock()
		if err != nil {
			return fail(err)
		}
		target.State = new(d.State())
		return target
	}
	if conversation.Owner.Surface != "chat" || !agent.ValidSessionID(conversation.Key.AgentID, conversation.Key.NativeID) ||
		conversation.PendingHandoff.ID != "" && conversation.PendingHandoff.Stage != "target-failed" && conversation.PendingHandoff.Stage != "ownership-unknown" {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.chatUnsavedOrHandoff"))
	}
	if pane := session.Pane(target.PaneID); pane != nil && pane.Command.Kind == model.Shell && pane.Foreground != "" {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.sourceShellRunningCommand"))
	}
	if liveTerminalWriter(next, conversation.Key, "") {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.otherTerminalUsesChat"))
	}
	lock, err := chatWriterLock(conversation.Key)
	if err != nil {
		d.mu.Unlock()
		return fail(err)
	}
	if profile, err := chatIdentity(conversation.Key.AgentID); err != nil || profile != conversation.Key.ProfileID {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.originalCLILoginMismatch"))
	}
	if err := requireCodexRollout(conversation.Key); err != nil {
		d.mu.Unlock()
		return fail(err)
	}
	operation := request.Chat.ClientID
	if operation == "" {
		operation = rand.Text()
	}
	conversation.PendingHandoff = model.Handoff{ID: operation, SourceTab: request.TabID, SourcePane: target.PaneID, Target: "terminal", Stage: "releasing"}
	next.Conversations[conversation.ID] = conversation
	err = d.save(next)
	d.mu.Unlock()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	snapshot, err := callChatHost(ctx, d.profile, conversation.ID, conversation.Owner.Instance, ipc.Control{Op: "snapshot"})
	endpoint := ipc.ChatHostProfile(d.profile, conversation.ID)
	if err == nil && snapshot.ChatHost != nil {
		if snapshot.ChatHost.Working || len(snapshot.ChatHost.Pending) > 0 {
			d.finishChatHandoff(conversation, "", "")
			return fail(i18n.NewError("backend.finishChatTurnAndApprovals"))
		}
		_, _ = callChatHost(ctx, d.profile, conversation.ID, conversation.Owner.Instance, ipc.Control{Op: "release", Chat: request.Chat})
	}
	// The host exits after the provider is reaped. Its lock also covers a lost release reply.
	if !waitChatUnlock(ctx, filepath.Join(endpoint.Root, endpoint.Socket+".lock")) || !waitChatUnlock(ctx, lock) || detachedChatProcess(endpoint, conversation.Owner.Instance) {
		d.finishChatHandoff(conversation, "ownership-unknown", i18n.T(d.language(), "backend.originalProcessExitUnconfirmed"))
		return fail(i18n.NewError("backend.chatExitUnconfirmedRetry"))
	}
	return d.openHandoffTerminal(request.SessionID, conversation, lock, request.TerminalPalette, target.PaneID)
}

func (d *Daemon) reopenChatTerminal(request ipc.Control) ipc.Result {
	d.mu.Lock()
	current, exists := d.state.Conversations[request.Chat.ConversationID]
	if !exists || current.Owner.Surface != "terminal" || current.Owner.Generation != request.Chat.Generation ||
		current.Key.AgentID != "codex" || !validAgentID(current.Key.NativeID) || current.PendingHandoff.ID != "" {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.chatCannotReopen"))
	}
	source := d.state.Session(request.SessionID).Pane(current.Owner.Instance)
	if source == nil || !terminalWriterReleased(*source) || liveTerminalWriter(d.state, current.Key, source.ID) {
		d.mu.Unlock()
		return fail(i18n.NewError("backend.stopSourceCodex"))
	}
	d.mu.Unlock()
	profile, err := chatIdentity(current.Key.AgentID)
	if err != nil || profile != current.Key.ProfileID {
		return fail(i18n.NewError("backend.originalCLILoginMismatch"))
	}
	if err := requireCodexRollout(current.Key); err != nil {
		return fail(err)
	}
	lock, err := chatWriterLock(current.Key)
	if err != nil {
		return fail(err)
	}
	current.CodexShared = true
	return d.openHandoffTerminal(request.SessionID, current, lock, request.TerminalPalette, request.Chat.PaneID)
}

func (d *Daemon) startConversationPane(state model.State, session model.Session, previous model.Pane, restore bool) (model.Pane, *terminal, error) {
	conversation, exists := state.Conversations[previous.ConversationID]
	if !exists || conversation.Owner.Surface != "terminal" || conversation.Owner.Instance != previous.ID ||
		conversation.PendingHandoff.ID != "" || !agent.ValidSessionID(conversation.Key.AgentID, conversation.Key.NativeID) {
		return previous, nil, i18n.NewError("backend.chatAlreadyOwned")
	}
	profile, err := chatIdentity(conversation.Key.AgentID)
	if err != nil || profile != conversation.Key.ProfileID {
		return previous, nil, i18n.NewError("backend.originalCLILoginMismatch")
	}
	if err := requireCodexRollout(conversation.Key); err != nil {
		return previous, nil, err
	}
	lock, err := chatWriterLock(conversation.Key)
	if err != nil {
		return previous, nil, err
	}
	release, err := lockHostFile(lock, false)
	if err != nil {
		return previous, nil, i18n.NewError("backend.otherProcessOwnsChat")
	}
	release()
	options, title, err := commandOptionsWithPath(conversation.CWD, previous.Command, d.state.Settings.AgentPaths[previous.Command.AgentName])
	if err != nil {
		return previous, nil, err
	}
	pane, term, err := d.startPreparedPaneMode(session.ID, previous.Command, previous.ID, conversation.Key.NativeID, session.Name, restore, "", options, title, nil, conversation.CodexShared, lock)
	if err != nil {
		return previous, nil, err
	}
	pane.ConversationID, pane.Agent, pane.Name = previous.ConversationID, previous.Agent, previous.Name
	return pane, term, nil
}

func waitChatUnlock(ctx context.Context, path string) bool {
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		release, err := lockHostFile(path, false)
		if err == nil {
			release()
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
}

func (d *Daemon) openHandoffTerminal(sessionID string, conversation model.Conversation, lock string, palette *ipc.TerminalPalette, sourcePane string) ipc.Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	session := next.Session(sessionID)
	current, known := next.Conversations[conversation.ID]
	if session == nil || !known || current.Owner != conversation.Owner || current.PendingHandoff.ID != conversation.PendingHandoff.ID {
		return fail(i18n.NewError("backend.chatOwnershipChanged"))
	}
	command := model.Command{Kind: model.AgentTool, AgentName: current.Key.AgentID}
	options, title, err := commandOptionsWithPath(current.CWD, command, next.Settings.AgentPaths[command.AgentName])
	if err != nil {
		return d.failedHandoffTerminalLocked(next, current, err)
	}
	if current.Owner.Surface == "terminal" {
		current.CodexShared = conversation.CodexShared
	}
	previous := handoffTerminalPane(session, current)
	if sourcePane != "" {
		previous = session.Pane(sourcePane)
		if previous == nil || !previous.ChatOpen || previous.ConversationID != current.ID || !terminalWriterReleased(*previous) ||
			previous.Command.Kind == model.Shell && previous.Foreground != "" {
			return d.failedHandoffTerminalLocked(next, current, i18n.NewError("backend.sourcePaneChanged"))
		}
	}
	paneID := rand.Text()
	if previous != nil {
		endpoint := ipc.HostProfile(d.profile, previous.ID)
		if release, lockErr := lockHost(endpoint); lockErr == nil {
			release()
			paneID = previous.ID
		} else if sourcePane == "" {
			previous = nil
		}
	}
	pane, term, err := d.startPreparedPaneMode(session.ID, command, paneID, current.Key.NativeID, session.Name, false, "", options, title, palette, current.CodexShared, lock)
	if err != nil {
		return d.failedHandoffTerminalLocked(next, current, err)
	}
	pane.Agent = model.CommandKind(current.Key.AgentID)
	pane.ConversationID = current.ID
	tabID := ""
	var oldPane string
	if previous != nil {
		oldPane = previous.ID
		tabID = session.TabForPane(oldPane).ID
		pane.Name, pane.ForkedFrom = previous.Name, previous.ForkedFrom
		session.ReplacePane(oldPane, pane)
		if oldPane != pane.ID && next.Attention.Forget(oldPane) {
			next.Attention.Revision++
		}
	} else {
		tabID = rand.Text()
		session.Tabs = append(session.Tabs, model.Tab{ID: tabID, Kind: model.TerminalTab,
			Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}})
	}
	session.SelectTab(tabID)
	current.Owner = model.ConversationOwner{Surface: "terminal", Instance: pane.ID, Generation: current.Owner.Generation + 1}
	current.PendingHandoff = model.Handoff{}
	next.Conversations[current.ID] = current
	if err = d.save(next); err != nil {
		term.retire()
		return fail(err)
	}
	if old := d.terminals[oldPane]; old != nil {
		d.dropPaneFocus(oldPane)
		delete(d.terminals, oldPane)
		old.retire()
	}
	d.trackTerminal(term)
	return ipc.Result{SessionID: session.ID, TabID: tabID, PaneID: pane.ID, State: new(d.state.Clone())}
}

func (d *Daemon) failedHandoffTerminalLocked(next model.State, current model.Conversation, problem error) ipc.Result {
	current.PendingHandoff.Stage, current.PendingHandoff.Problem = "target-failed", i18n.ErrorText(next.Settings.Language, problem)
	next.Conversations[current.ID] = current
	return fail(errors.Join(problem, d.save(next)))
}

// Only a stopped dedicated CLI can be relaunched in place. A user shell
// survives the handoff and keeps its own pane and scrollback.
func handoffTerminalPane(session *model.Session, conversation model.Conversation) *model.Pane {
	if session == nil {
		return nil
	}
	var best *model.Pane
	for i := range session.Tabs {
		tab := &session.Tabs[i]
		if tab.Kind != model.TerminalTab {
			continue
		}
		for j := range tab.Panes {
			pane := &tab.Panes[j]
			provider := agent.SessionProvider(agent.ID(pane.Command.AgentKind()))
			if pane.Status == model.Running || pane.ConversationID != conversation.ID ||
				provider != conversation.Key.AgentID || pane.AgentID != conversation.Key.NativeID ||
				pane.AgentProfile != conversation.Key.ProfileID {
				continue
			}
			if best == nil || pane.AgentStartedAt.After(best.AgentStartedAt) {
				best = pane
			}
		}
	}
	return best
}
