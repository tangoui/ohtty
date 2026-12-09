package daemon

import (
	"fmt"
	"time"

	agentcatalog "github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agenthook"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func (d *Daemon) receiveHook(sessionID, paneID string, report ipc.HookReport) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	terminal := d.terminals[paneID]
	// Each refusal names its check: the hook CLI shows it under
	// OHTTY_HOOK_DEBUG=1, and the error still matches ipc.ErrProtocol.
	switch {
	case terminal == nil:
		return fmt.Errorf("%w: no terminal for the pane", ipc.ErrProtocol)
	case terminal.sessionID != sessionID:
		return fmt.Errorf("%w: the pane belongs to another session", ipc.ErrProtocol)
	case terminal.instance != report.Instance:
		return fmt.Errorf("%w: stale pane instance", ipc.ErrProtocol)
	}
	running := terminal.agentKind
	if running == "" || running == model.Shell {
		running = terminal.command.agent
	}
	if report.Agent == model.Claude && borrowsClaudeHooks[running] {
		report.Agent = running
	}
	item, known := agentcatalog.Lookup(agentcatalog.ID(report.Agent))
	if !known || !item.HasHooks {
		return fmt.Errorf("%w: %s has no hooks", ipc.ErrProtocol, report.Agent)
	}
	if terminal.agentKind != "" && terminal.agentKind != model.Shell && terminal.agentKind != report.Agent {
		return fmt.Errorf("%w: the pane runs %s, not %s", ipc.ErrProtocol, terminal.agentKind, report.Agent)
	}
	next := d.state.Clone()
	session := sessionOwningPane(&next, sessionID, paneID)
	if session == nil {
		return fmt.Errorf("%w: no session owns the pane", ipc.ErrProtocol)
	}
	sessionID = session.ID
	pane := session.Pane(paneID)
	if pane == nil || pane.Status != model.Running {
		return fmt.Errorf("%w: the pane is not running", ipc.ErrProtocol)
	}
	wasWorking := pane.Working
	provider := agentcatalog.ID(report.Agent)
	if pane.ForkedFrom != "" && pane.ForkedFrom == report.AgentID {
		return nil
	}
	if pane.AgentID != "" && report.AgentID != "" && pane.AgentID != report.AgentID &&
		!(report.Identity && report.Startup == "clear" && pane.ConversationID == "") {
		return nil
	}
	bindIdentity := agentcatalog.ValidSessionID(provider, report.AgentID)
	if bindIdentity && provider == "codex" && pane.AgentID != report.AgentID {
		profile, err := chatIdentity(provider)
		bindIdentity = err == nil && (pane.AgentProfile == "" || pane.AgentProfile == profile) &&
			requireCodexRollout(model.ConversationKey{AgentID: provider, ProfileID: profile, NativeID: report.AgentID}) == nil
	}
	if bindIdentity {
		pane.Agent, pane.AgentID = report.Agent, report.AgentID
		if conversation, found := next.Conversations[pane.ConversationID]; found && conversation.Owner.Instance == paneID && conversation.Key.NativeID == "" {
			conversation.Key.NativeID = report.AgentID
			next.Conversations[conversation.ID] = conversation
		}
	}
	if report.Identity {
		if pane.AgentID == "" {
			return nil
		}
		return d.save(next)
	}
	if report.Prompt {
		terminal.hookReports.prompt()
		terminal.turnSawBusy = false
		pane.Working = true
		d.startFilesAIRoundLocked(terminal, report.Agent, report.TurnID, time.Now(), true)
		// A new turn supersedes the previous turn's alert from the same agent.
		current := next.Attention.Latest[paneID]
		if current.Source == string(report.Agent) && (current.Reason == model.Approval || current.Reason == model.Answer ||
			current.Reason == model.Done || current.Reason == model.TerminalNotice) {
			next.Attention.Forget(paneID)
			next.Attention.Revision++
		} else if wasWorking && !bindIdentity {
			return nil
		}
		return d.save(next)
	}
	if report.AgentID == "" {
		report.AgentID = pane.AgentID
	}
	if terminal.agentKind == model.Shell && !terminal.command.started.IsZero() {
		terminal.command.agent = report.Agent
	}
	if report.ClearAnswer {
		current := next.Attention.Latest[paneID]
		if report.Agent != model.Claude || current.Source != "claude" || current.Reason != model.Answer ||
			(current.ToolUseID != "" && report.ToolUseID != "" && current.ToolUseID != report.ToolUseID) {
			return nil
		}
		next.Attention.Forget(paneID)
		terminal.lastApproval = string(model.Answer)
		pane.Working = true
	} else if report.ClearApproval {
		current := next.Attention.Latest[paneID]
		// Claude clears questions with ClearAnswer; other agents report the
		// question tool finishing like any other tool.
		answer := current.Reason == model.Answer && report.Agent != model.Claude
		if current.Source == string(report.Agent) && (current.Reason == model.Approval || current.Reason == model.Inferred || answer) &&
			(current.ToolUseID == "" || report.ToolUseID == "" || current.ToolUseID == report.ToolUseID) {
			next.Attention.Forget(paneID)
			pane.Working = true
		} else {
			return nil
		}
	} else {
		if report.Reason != model.Approval && report.Reason != model.Answer && report.Reason != model.Done && report.Reason != model.Failure {
			return ipc.ErrProtocol
		}
		current := next.Attention.Latest[paneID]
		if terminal.hookReports.duplicate(report, time.Now()) || duplicateStatus(current, report, time.Now()) {
			return nil
		}
		if current.Source == string(report.Agent) && report.Event == "Notification" &&
			(report.Reason == model.Approval || report.Reason == model.Answer) && current.Reason == report.Reason &&
			time.Since(current.At) < 4*time.Second {
			return nil
		}
		if current.Source == "claude" && current.Reason == model.Answer && current.ToolUseID != "" &&
			report.Agent == model.Claude && report.Reason == model.Answer && report.ToolUseID == "" {
			return nil
		}
		pane.Working = false
		tabID := ""
		if tab := next.Session(sessionID).TabForPane(paneID); tab != nil {
			tabID = tab.ID
		}
		next.Attention.Publish(model.AttentionEvent{HostID: next.Session(sessionID).HostID, SessionID: sessionID, PaneID: paneID, TabID: tabID,
			Reason: report.Reason, Source: string(report.Agent), Summary: model.SafeSummary(report.Summary), At: time.Now(),
			ToolUseID: report.ToolUseID}, d.isFocused(paneID))
	}
	if pane.Working != wasWorking {
		// The pane changed too; save broadcasts the state and the alerts.
		next.Attention.Revision++
		if err := d.save(next); err != nil {
			return err
		}
	} else if err := d.saveAttention(next, true); err != nil {
		return err
	}
	if !report.ClearApproval && report.Reason == model.Done {
		d.finishFilesAIRoundLocked(terminal, report.Agent, report.TurnID, time.Now())
		d.gitChangedLocked(sessionID)
	}
	return nil
}

// notifyFromPane turns a hook report without ohtty's environment into one
// from the pane the hook runs in. Some agents (Muse) clear the environment of
// their hooks, so the hook process's ancestry finds the pane instead.
func (d *Daemon) notifyFromPane(pid int, request ipc.Control) ipc.Control {
	source := resolveAIIdentity(pid, ipc.AIHint{}, d.terminalSources(), ipc.LookupProcess).aiSource
	if source.pane == "" {
		return request
	}
	request.Op, request.SessionID, request.PaneID = "notifyEvent", source.session, source.pane
	request.Hook.Instance, request.Hook.TerminalHost = source.instance, model.TerminalHost{}
	return request
}

// borrowsClaudeHooks lists agents that run the hooks in Claude Code's
// settings and report as Claude; the pane tells them apart.
var borrowsClaudeHooks = map[model.CommandKind]bool{"dsh": true, "continue": true, "cursor": true, "grok": true, "devin": true}

func (d *Daemon) receiveExternalHook(report ipc.HookReport) error {
	if !d.hosted || d.profile.Scope != "" || report.Instance != "" ||
		(report.Agent != model.Claude && report.Agent != model.Codex) ||
		!agentcatalog.ValidSessionID(agentcatalog.ID(report.Agent), report.AgentID) ||
		(report.Reason != model.Done && report.Reason != model.Answer && report.Reason != model.Approval) {
		return ipc.ErrProtocol
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	if len(d.externalNotices) >= 32 || d.externalHooks.duplicate(report, now) {
		return nil
	}
	d.externalNotices = append(d.externalNotices, model.AttentionEvent{
		Reason: report.Reason, Source: string(report.Agent), Summary: model.SafeSummary(report.Summary), At: now,
		TerminalHost: report.TerminalHost.Validated(),
	})
	select {
	case d.deliveryWake <- struct{}{}:
	default:
	}
	return nil
}

func (d *Daemon) receiveHookTest(sessionID string, report ipc.HookReport) error {
	if agenthook.TestPayload(string(report.Agent)) == "" || report.Reason != model.Done {
		return ipc.ErrProtocol
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	event := model.AttentionEvent{
		Key: model.HookTestKey(sessionID), SessionID: sessionID, Reason: report.Reason,
		Source: string(report.Agent), Test: true, At: time.Now(),
	}
	if sessionID != "" {
		session := next.Session(sessionID)
		if session == nil {
			return ipc.ErrProtocol
		}
		event.HostID, event.TabID = session.HostID, session.ActiveTab
	}
	next.Attention.Publish(event, false)
	return d.saveAttention(next, true)
}

func (d *Daemon) ReadStandaloneHookTest(sequence uint64) {
	if sequence != 0 {
		_ = d.readAttention(model.HookTestKey(""), sequence)
	}
}
