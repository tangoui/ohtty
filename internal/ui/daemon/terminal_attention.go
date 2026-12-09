package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	agentcatalog "github.com/tangoui/ohtty/internal/core/agent"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func (d *Daemon) handleTerminalEvents(t *terminal, events []vt.Event) {
	if len(events) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.terminals[t.paneID] != t {
		return
	}
	owner := sessionOwningPane(&d.state, t.sessionID, t.paneID)
	if owner == nil {
		return
	}
	sessionID := owner.ID
	now := time.Now()
	for _, e := range events {
		if e.Kind == vt.EventCommandEnd && e.HasExitCode {
			d.gitChangedLocked(sessionID)
		}
		if e.Kind == vt.EventNotification {
			current := d.state.Attention.Latest[t.paneID]
			summary := model.SafeSummary(strings.TrimSpace(strings.TrimSpace(e.Title) + " " + e.Body))
			if summary != "" && (current.Reason != model.Approval && current.Reason != model.Answer) &&
				!(current.Summary == summary && now.Sub(current.At) < 2*time.Second) {
				_ = d.publishAttentionLocked(model.AttentionEvent{SessionID: sessionID, PaneID: t.paneID,
					Reason: model.TerminalNotice, Source: "osc", Summary: summary, At: now})
			}
		}
		if e.Kind == vt.EventBell {
			d.agentBellLocked(t, sessionID, now)
		}
		if e.Kind == vt.EventDirectory {
			d.updateDirectoryLocked(t, e.Directory)
		}
		if result := t.command.observe(e, now, d.state.Settings.Notifications); result.Reason != "" {
			result.SessionID, result.PaneID = sessionID, t.paneID
			_ = d.publishAttentionLocked(result)
		}
		if e.Kind == vt.EventCommandStart {
			d.recordShellAgentLocked(t, t.command.line, now)
			d.updateForegroundLocked(t, commandProgram(t.command.line), model.DevelopmentCommand(t.command.line), now)
		} else if e.Kind == vt.EventCommandEnd {
			d.finishShellAgentLocked(t, now)
			d.updateForegroundLocked(t, "", "", now)
		}
	}
}

func (d *Daemon) recordShellAgentLocked(t *terminal, line string, at time.Time) {
	provider := model.CommandKind(agentcatalog.SessionProvider(agentcatalog.ID(commandAgent(line))))
	pane := sessionOwningPane(&d.state, t.sessionID, t.paneID).Pane(t.paneID)
	if t.ssh || pane == nil || pane.Command.Kind != model.Shell || agentcatalog.SessionSupportFor(agentcatalog.ID(provider)).Resume != agentcatalog.Supported {
		return
	}
	d.discardFilesAIPaneLocked(t.paneID)
	pane.Agent, pane.AgentStartedAt, pane.AgentDirectory = provider, at, t.cwd
	if filepath.IsAbs(pane.CurrentDir) {
		pane.AgentDirectory = pane.CurrentDir
	}
	pane.AgentStoppedAt = time.Time{}
	pane.ConversationID = ""
	t.hookReports = hookDedup{}
	pane.AgentID = explicitTerminalAgentID(provider, line)
	pane.AgentProfile, _ = chatIdentity(agentcatalog.ID(provider))
}

func (d *Daemon) finishShellAgentLocked(t *terminal, at time.Time) {
	pane := sessionOwningPane(&d.state, t.sessionID, t.paneID).Pane(t.paneID)
	if t.ssh || pane == nil || pane.Command.Kind != model.Shell || pane.AgentStartedAt.IsZero() || !pane.AgentStoppedAt.IsZero() {
		return
	}
	pane.AgentStoppedAt = at
	pane.Working = false
	d.discardFilesAIPaneLocked(t.paneID)
	if err := d.save(d.state.Clone()); err != nil {
		return
	}
}

func explicitTerminalAgentID(provider model.CommandKind, line string) string {
	return agentcatalog.TerminalSessionID(agentcatalog.ID(provider), line)
}

func (d *Daemon) updateForegroundLocked(t *terminal, program, development string, at time.Time) {
	pane := sessionOwningPane(&d.state, t.sessionID, t.paneID).Pane(t.paneID)
	if pane == nil || pane.Foreground == program && program == "" {
		return
	}
	pane.Foreground = program
	pane.LastActivity = at
	if program == "" {
		pane.Working = false
	}
	if program != "" {
		switch {
		case development != "":
			pane.RecentProgram = development
		case program == "cd" || program == "pwd" || program == "pushd" || program == "popd":
			// Navigation changes the directory label, not the program label.
		default:
			pane.RecentProgram = program
		}
	}
	frame := ipc.Marshal(ipc.State, 0, 0, d.eventSeq.Add(1), d.state)
	d.broadcastStateLocked(d.state, frame)
}

var localDirectoryHost, _ = os.Hostname()

func (d *Daemon) updateDirectoryLocked(t *terminal, directory vt.Directory) {
	dir, remote := terminalDirectory(directory)
	owner := sessionOwningPane(&d.state, t.sessionID, t.paneID)
	pane := owner.Pane(t.paneID)
	if pane == nil {
		return
	}
	if t.ssh && strings.HasPrefix(directory.Path, "/") {
		dir, remote = directory.Path, true
	} else if remote {
		dir = pane.CurrentDir
	} else if dir == "" {
		return
	}
	if pane.CurrentDir == dir && pane.CurrentDirRemote == remote {
		return
	}
	next := d.state.Clone()
	pane = next.Session(owner.ID).Pane(t.paneID)
	pane.CurrentDir, pane.CurrentDirRemote = dir, remote
	if d.saveState(next) == nil && !remote {
		t.cwd = dir
		d.updateFilesAIDirectoryLocked(t, dir)
	}
}

func terminalDirectory(directory vt.Directory) (string, bool) {
	dir := directory.Path
	if runtime.GOOS == "windows" && len(dir) >= 3 && dir[0] == '/' && dir[2] == ':' {
		dir = filepath.FromSlash(dir[1:])
	}
	host := strings.TrimSuffix(directory.Host, ".")
	remote := host != "" && !strings.EqualFold(host, "localhost") &&
		!strings.EqualFold(host, strings.TrimSuffix(localDirectoryHost, "."))
	if remote {
		return "", true
	}
	if !filepath.IsAbs(dir) {
		return "", false
	}
	return dir, false
}

func (d *Daemon) scanApproval(t *terminal) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.terminals[t.paneID] != t {
		return
	}
	owner := sessionOwningPane(&d.state, t.sessionID, t.paneID)
	if owner == nil {
		return
	}
	agent := t.agentKind
	if t.command.agent != "" {
		agent = t.command.agent
	}
	if _, ok := agentcatalog.Lookup(agentcatalog.ID(agent)); !ok {
		return
	}
	if agent == model.Codex {
		d.resolveCodexBellLocked(t, owner.ID, time.Now())
	}
	settings := d.state.Settings.Notifications
	idle := settings.Idle()
	if agent == model.Claude {
		idle = 1500 * time.Millisecond
	}
	latest := d.state.Attention.Latest[t.paneID]
	t.mu.Lock()
	lastOutput := t.lastOutput
	quiet := time.Since(lastOutput) >= idle && !lastOutput.IsZero()
	if t.retired || t.stopped {
		t.mu.Unlock()
		return
	}
	r := &t.approvalScan
	if !r.valid || r.sequence != t.sequence {
		current := approvalScreenText(t.emulator.Screen())
		*r = approvalScan{valid: true, sequence: t.sequence, text: current, busy: screenShowsBusy(current)}
	}
	t.mu.Unlock()
	d.trackWorkingLocked(t, owner.Pane(t.paneID), latest, r.busy, lastOutput)
	if !quiet && !latest.Guessed && latest.Reason != model.Inferred {
		return
	}
	if r.agent != agent || !slices.Equal(r.patterns, settings.ApprovalPatterns) {
		r.agent, r.patterns = agent, slices.Clone(settings.ApprovalPatterns)
		r.reason, r.key = "", ""
		if agent == model.Claude {
			r.reason = claudeScreenReason(r.text)
			r.key = string(r.reason)
		} else if approvalScreen(r.text, r.patterns) {
			r.reason, r.key = model.Inferred, r.text
		}
	}
	reason, key := r.reason, r.key
	if reason == "" {
		t.lastApproval = ""
		if latest.Guessed || latest.Reason == model.Inferred {
			next := d.state.Clone()
			next.Attention.Forget(t.paneID)
			_ = d.saveAttention(next, true)
		}
		return
	}
	if !quiet || t.lastApproval == key ||
		(!latest.Guessed && (latest.Reason == model.Approval || latest.Reason == model.Answer)) {
		return
	}
	t.lastApproval = key
	_ = d.publishAttentionLocked(model.AttentionEvent{
		SessionID: owner.ID, PaneID: t.paneID, Reason: reason, Source: string(agent),
		Guessed: true,
	})
}

// Output and grid resize frames both advance sequence under terminal.mu.
// Cache only screen-derived facts; notification state and deadlines remain live.
type approvalScan struct {
	valid, busy bool
	sequence    uint64
	text, key   string
	agent       model.CommandKind
	patterns    []string
	reason      model.Reason
}

func approvalScreenText(screen *vt.Screen) string {
	var text strings.Builder
	_, rows := screen.Size()
	for row := 0; row < rows; row++ {
		for _, cell := range screen.BufferLine(screen.ScrollbackLen() + row).Cells {
			if cell.Rune == 0 {
				if cell.Width != 0 {
					text.WriteByte(' ')
				}
			} else {
				text.WriteRune(cell.Rune)
			}
		}
		text.WriteByte('\n')
	}
	return text.String()
}

func claudeScreenReason(screen string) model.Reason {
	lines := strings.Split(screen, "\n")
	for i, raw := range lines {
		line := strings.ToLower(strings.TrimSpace(raw))
		if strings.HasPrefix(line, "enter to select") && strings.Contains(line, "navigate") &&
			(strings.Contains(line, "↑/↓") || strings.Contains(line, "↑↓")) &&
			strings.Contains(line, "esc to cancel") {
			for _, choice := range lines[max(0, i-14):i] {
				if strings.HasPrefix(strings.TrimSpace(choice), "❯") {
					return model.Answer
				}
			}
		}
		if strings.HasPrefix(line, "do you want to ") && strings.HasSuffix(line, "?") {
			yes, no := false, false
			for _, choice := range lines[i+1 : min(i+12, len(lines))] {
				option := strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(choice), "❯> ")))
				yes = yes || strings.HasPrefix(option, "1. yes")
				no = no || strings.Contains(option, ". no")
			}
			if yes && no {
				return model.Approval
			}
		}
	}
	return ""
}

func (d *Daemon) acknowledgeTerminalInput(key streamKey, t *terminal) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.terminals[t.paneID] != t || d.attentionFocus[key] != t.paneID {
		return
	}
	current := d.state.Attention.Latest[t.paneID]
	guessed := current.Source == "claude" && current.Guessed
	if !guessed && !current.Unread {
		return
	}
	next := d.state.Clone()
	if guessed {
		next.Attention.Forget(t.paneID)
		_ = d.saveAttention(next, true)
	} else if next.Attention.Read(t.paneID, 0) {
		_ = d.saveAttention(next, true)
	}
}

func (d *Daemon) watchApproval(t *terminal) {
	timer := time.NewTicker(500 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-d.stopping:
			return
		case <-t.reaped:
			return
		case <-timer.C:
			d.scanApproval(t)
		}
	}
}

// agentBellLocked turns a bell from a running agent into an alert. Agents
// without hooks (Aider, Amp, Ante and others) ring when a turn ends or a
// confirmation waits. Bells in a plain shell, such as failed completion, and
// bells that a hook already explained stay silent.
func (d *Daemon) agentBellLocked(t *terminal, sessionID string, now time.Time) {
	agent := t.agentKind
	if agent == "" || agent == model.Shell {
		agent = t.command.agent
	}
	if agent == "" || agent == model.Shell || t.ssh {
		return
	}
	current := d.state.Attention.Latest[t.paneID]
	if now.Sub(current.At) < 3*time.Second || current.Reason == model.Approval || current.Reason == model.Answer {
		return
	}
	if agent == model.Codex {
		// Codex can ring for completion, approval or a question. It writes
		// the bell before redrawing the corresponding screen.
		t.codexBell = now
		return
	}
	d.publishAgentBellLocked(t, sessionID, agent, model.TerminalNotice, now)
}

func (d *Daemon) resolveCodexBellLocked(t *terminal, sessionID string, now time.Time) {
	at := t.codexBell
	if at.IsZero() || now.Sub(at) < 150*time.Millisecond {
		return
	}
	t.codexBell = time.Time{}
	if current := d.state.Attention.Latest[t.paneID]; !current.At.Before(at) {
		return
	}
	t.mu.Lock()
	idle := t.takeoverPromptLocked(model.Codex, "")
	t.mu.Unlock()
	reason := model.TerminalNotice
	if idle {
		reason = model.Done
	}
	d.publishAgentBellLocked(t, sessionID, model.Codex, reason, at)
}

func (d *Daemon) publishAgentBellLocked(t *terminal, sessionID string, agent model.CommandKind, reason model.Reason, at time.Time) {
	var summary string
	if reason == model.TerminalNotice {
		summary = i18n.T(d.state.Settings.Language, "backend.agentBell")
	}
	_ = d.publishAttentionLocked(model.AttentionEvent{SessionID: sessionID, PaneID: t.paneID,
		Reason: reason, Source: string(agent), Summary: summary, At: at})
}
