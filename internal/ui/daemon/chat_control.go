package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/acp"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/pty"
)

func chatIdentity(id agent.ID) (string, error) {
	path, err := chatProviderRoot(id)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(path))), nil
}

func chatProviderRoot(id agent.ID) (string, error) {
	return agent.SessionRoot(id)
}

func (d *Daemon) chatCommand(id agent.ID, cwd, native string, trusted bool) (agent.StartRequest, error) {
	if chatAdapter(id) == nil {
		return agent.StartRequest{}, errors.New("this agent has no chat adapter")
	}
	host := agentHost()
	inventory, err := agent.Probe(context.Background(), host, id)
	if err != nil {
		return agent.StartRequest{}, err
	}
	if inventory.Selected().Path == "" && runtime.GOOS != "windows" {
		shell, _ := pty.DefaultShell()
		host.LoginPath, err = loginPath(shell, false)
		if err != nil {
			return agent.StartRequest{}, err
		}
		inventory, err = agent.Probe(context.Background(), host, id)
		if err != nil {
			return agent.StartRequest{}, err
		}
	}
	if inventory.Selected().Path == "" {
		return agent.StartRequest{}, errors.New("agent CLI is unavailable")
	}
	return agent.StartRequest{Instance: inventory.Selected(), Directory: canonicalChatDirectory(cwd), ResumeExact: native, Trusted: trusted}, nil
}

func (d *Daemon) createChat(request ipc.Control) ipc.Result {
	if !d.hosted {
		return fail(errors.New("chat needs a persistent ohtty daemon"))
	}
	d.mu.Lock()
	current := d.state.Session(request.SessionID)
	directory := request.Dir
	if current != nil && current.HostID == "local" {
		directory = current.Dir
		if pane := current.Pane(request.PaneID); pane != nil && !pane.CurrentDirRemote && pane.CurrentDir != "" {
			directory = pane.CurrentDir
		}
		if tab := current.Tab(request.TabID); tab != nil && tab.Kind == model.ChatTab {
			directory = d.state.Conversations[tab.ConversationID].CWD
		}
	}
	if request.SessionID != "" && (current == nil || current.HostID != "local") {
		d.mu.Unlock()
		return fail(errors.New("chat needs a local workspace"))
	}
	d.mu.Unlock()
	cwd, err := sessionDirectory(directory)
	if err != nil {
		return fail(err)
	}
	profileID, err := chatIdentity(request.Chat.AgentID)
	if err != nil {
		return fail(err)
	}
	request.Chat.AgentID = agent.SessionProvider(request.Chat.AgentID)
	waitForTrust := agent.ChatNeedsTrust(request.Chat.AgentID) && !request.Chat.Trusted
	if waitForTrust && !request.Chat.DeferTrust {
		return fail(errors.New("confirm the workspace before opening this agent chat"))
	}
	if len(request.Chat.Text)+len(request.Chat.Context) > 64<<10 {
		return fail(i18n.NewError("backend.chatDraftTooLong"))
	}
	var command agent.StartRequest
	if !waitForTrust {
		command, err = d.chatCommand(request.Chat.AgentID, cwd, "", request.Chat.Trusted)
		if err != nil {
			return fail(err)
		}
	}
	key := model.ConversationKey{AgentID: request.Chat.AgentID, HostID: "local", ProfileID: profileID}
	result := d.openChat(request.SessionID, cwd, key, command, "", request.Chat)
	if result.Error == "" && request.RememberAgent && result.ChatHost != nil && result.ChatHost.HostPID != 0 {
		d.mu.Lock()
		next := d.state.Clone()
		if next.Settings.AgentChoices == nil {
			next.Settings.AgentChoices = make(map[string]model.AgentLaunchChoice)
		}
		next.Settings.AgentChoices["local"] = model.AgentLaunchChoice{AgentID: key.AgentID, Surface: "chat", Model: request.Chat.Model, Effort: request.Chat.Effort}
		_ = d.save(next)
		result.State = new(d.state.Clone())
		d.mu.Unlock()
	}
	return result
}

func (d *Daemon) openChat(sessionID, cwd string, key model.ConversationKey, command agent.StartRequest, parent string, draft ipc.ChatRequest) ipc.Result {
	id, instance, tabID := rand.Text(), rand.Text(), rand.Text()
	conversation := model.Conversation{ID: id, CWD: cwd, Key: key, ParentID: parent, Trusted: command.Trusted, Draft: draft.Text, DraftContext: draft.Context,
		Owner: model.ConversationOwner{Surface: "chat", Instance: instance, Generation: 1}}
	d.mu.Lock()
	next := d.state.Clone()
	conversation.Composer = next.InitialComposer(key, parent)
	if draft.Model != "" || draft.Effort != "" {
		conversation.Composer.Model, conversation.Composer.Effort = draft.Model, draft.Effort
	}
	if parent != "" {
		conversation.ParentCheckpoint = next.Conversations[parent].AttentionCursor
	}
	session := next.Session(sessionID)
	if session == nil {
		if sessionID != "" {
			d.mu.Unlock()
			return fail(errors.New("workspace closed during launch"))
		}
		next.Sessions = append(next.Sessions, model.Session{ID: rand.Text(), Name: filepath.Base(cwd), NameMode: "auto", Dir: cwd, HostID: "local"})
		session = &next.Sessions[len(next.Sessions)-1]
		next.AssignProjectGroup(session)
	}
	if next.Conversations == nil {
		next.Conversations = make(map[string]model.Conversation)
	}
	next.Conversations[id] = conversation
	session.MigrateTabs()
	session.Tabs = append(session.Tabs, model.Tab{ID: tabID, Kind: model.ChatTab, ConversationID: id})
	session.SelectTab(tabID)
	sessionID = session.ID
	err := d.save(next)
	d.mu.Unlock()
	if err != nil {
		return fail(err)
	}
	if command.Instance.Path == "" {
		return ipc.Result{SessionID: sessionID, TabID: tabID, State: new(d.State())}
	}
	config := chatHostConfig{ConversationID: id, Instance: instance, Generation: 1, Token: rand.Text(), Start: command, Key: key}
	snapshot, err := launchChatHost(d.profile, config, d.language())
	if errors.Is(err, acp.ErrAuthenticationRequired) {
		if err := d.recordChatAuthenticationRequired(conversation); err != nil {
			return fail(err)
		}
	} else if err != nil {
		_, _ = d.chatJournal.Append(id, []agent.ChatEvent{{ID: rand.Text(), Kind: "error", Text: i18n.ErrorText(d.language(), err)}})
	} else {
		d.syncChatIdentity(conversation, snapshot)
	}
	return ipc.Result{SessionID: sessionID, TabID: tabID, State: new(d.State()), ChatHost: &snapshot}
}

func (d *Daemon) syncChatIdentity(conversation model.Conversation, snapshot ipc.ChatHostSnapshot) error {
	if snapshot.NativeID == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	current, known := d.state.Conversations[conversation.ID]
	if !known || current.Owner != conversation.Owner {
		return i18n.NewError("backend.chatOwnershipChanged")
	}
	if current.Key.NativeID == snapshot.NativeID {
		return nil
	}
	if current.Key.NativeID != "" {
		return i18n.NewError("backend.vendorChatIDChanged")
	}
	next := d.state.Clone()
	current.Key.NativeID = snapshot.NativeID
	next.Conversations[current.ID] = current
	return d.save(next)
}

func (d *Daemon) chatOperation(request ipc.Control) ipc.Result {
	d.mu.Lock()
	conversation, known := d.state.Conversations[request.Chat.ConversationID]
	language := d.state.Settings.Language
	d.mu.Unlock()
	if !known {
		return fail(errors.New("chat no longer exists"))
	}
	if request.Op == "chatHistory" {
		result := d.chatHistory(request.Chat)
		if conversation.Owner.Surface != "chat" {
			return result
		}
		ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
		defer cancel()
		snapshot, err := callChatHost(ctx, d.profile, conversation.ID, conversation.Owner.Instance, ipc.Control{
			Op: "snapshot", Settings: model.Settings{Language: i18n.Resolve(language)},
		})
		if err == nil && snapshot.ChatHost != nil {
			result.ChatHost = snapshot.ChatHost
			d.syncChatIdentity(conversation, *snapshot.ChatHost)
		}
		return result
	}
	if conversation.Owner.Surface != "chat" || request.Chat.Generation != conversation.Owner.Generation || conversation.PendingHandoff.ID != "" {
		return fail(errors.New("chat ownership changed"))
	}
	action := map[string]string{"chatSend": "send", "chatAnswer": "answer", "chatInterrupt": "interrupt"}[request.Op]
	if action == "" {
		return fail(ipc.ErrProtocol)
	}
	title := ""
	if request.Op == "chatSend" {
		if err := composerSendSnapshot(conversation, &request.Chat); err != nil {
			return fail(err)
		}
		if conversation.Title == "" {
			title = model.ChatTitle(request.Chat.Text)
			if title == "" {
				title = i18n.T(language, "backend.chatAttachmentTitle")
			}
		}
		if request.Chat.Context != "" {
			request.Chat.Text = strings.TrimSpace(request.Chat.Text + "\n\n" + request.Chat.Context)
		}
	}
	if len(request.Chat.Images) > 0 {
		if request.Op != "chatSend" || conversation.Key.AgentID != "codex" {
			return fail(errors.New("this agent does not support images"))
		}
		files, cleanup, err := prepareChatImages(d.profile.Root, request.Chat.Images)
		if err != nil {
			return fail(err)
		}
		defer cleanup()
		request.Chat.Images = files
	}
	if request.Op == "chatSend" && confirmedClaudeBypass(conversation, request.Chat) {
		var err error
		conversation, err = d.prepareClaudeBypass(conversation, &request.Chat)
		if err != nil {
			return fail(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	result, err := callChatHost(ctx, d.profile, conversation.ID, conversation.Owner.Instance, ipc.Control{Op: action, Chat: request.Chat})
	if err != nil {
		return fail(err)
	}
	if result.Error == "" && title != "" {
		d.mu.Lock()
		next := d.state.Clone()
		if current, known := next.Conversations[conversation.ID]; known && current.Title == "" {
			current.Title = title
			next.Conversations[current.ID] = current
			if d.save(next) == nil {
				result.State = new(d.state.Clone())
			}
		}
		d.mu.Unlock()
	}
	return result
}
