package daemon

import (
	agentcatalog "github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"time"
)

func (d *Daemon) receiveHook(sessionID, paneID string, report ipc.HookReport) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	terminal := d.terminals[paneID]
	if terminal == nil || terminal.sessionID != sessionID || terminal.instance != report.Instance {
		return ipc.ErrProtocol
	}
	item, known := agentcatalog.Lookup(agentcatalog.ID(report.Agent))
	if !known || !item.HasHooks || (terminal.agentKind != "" && terminal.agentKind != model.Shell && terminal.agentKind != report.Agent) {
		return ipc.ErrProtocol
	}
	if report.TurnID != "" && report.TurnID == terminal.lastTurn {
		return nil
	}
	next := d.state.Clone()
	pane := next.Session(sessionID).Pane(paneID)
	if pane == nil || pane.Status != model.Running {
		return ipc.ErrProtocol
	}
	if validAgentID(report.AgentID) {
		pane.Agent, pane.AgentID = report.Agent, report.AgentID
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
	} else if report.ClearApproval {
		current := next.Attention.Latest[paneID]
		if current.Source == "codex" && (current.Reason == model.Approval || current.Reason == model.Inferred) {
			next.Attention.Forget(paneID)
		} else {
			return nil
		}
	} else {
		if report.Reason != model.Approval && report.Reason != model.Answer && report.Reason != model.Done {
			return ipc.ErrProtocol
		}
		current := next.Attention.Latest[paneID]
		if current.Source == "claude" && current.Reason == model.Answer && current.ToolUseID != "" &&
			report.Agent == model.Claude && report.Reason == model.Answer && report.ToolUseID == "" {
			return nil
		}
		tabID := ""
		if tab := next.Session(sessionID).TabForPane(paneID); tab != nil {
			tabID = tab.ID
		}
		next.Attention.Publish(model.AttentionEvent{HostID: next.Session(sessionID).HostID, SessionID: sessionID, PaneID: paneID, TabID: tabID,
			Reason: report.Reason, Source: string(report.Agent), Summary: model.SafeSummary(report.Summary), At: time.Now(),
			ToolUseID: report.ToolUseID}, d.isFocused(paneID))
	}
	if err := d.saveAttention(next, true); err != nil {
		return err
	}
	terminal.lastTurn = report.TurnID
	if !report.ClearApproval && report.Reason == model.Done {
		d.gitChangedLocked(sessionID)
	}
	return nil
}
