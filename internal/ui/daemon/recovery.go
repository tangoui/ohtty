package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func (d *Daemon) trackTerminal(term *terminal) {
	term.onEvents = d.handleTerminalEvents
	term.onStatus = d.handleProgramStatus
	d.terminals[term.paneID] = term
	go term.run(func(code int) { d.finished(term.sessionID, term.paneID, term, code) })
	go d.watchApproval(term)
}

func (d *Daemon) recoverTerminals() {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	d.sweepStaleHostLocks()
	d.reconcileOrphanHosts()
	changed := false
	var connected []*terminal
	var waiting [][2]string
	for i := range next.Sessions {
		s := &next.Sessions[i]
		for _, previous := range s.AllPanes() {
			if previous.RecoveryPaused || previous.ViewKind != "" {
				continue
			}
			pane, term := d.recoverPane(s, previous)
			if pane != previous {
				*s.Pane(previous.ID) = pane
				changed = true
			}
			if term != nil {
				connected = append(connected, term)
			} else if pane.Status == model.Running {
				waiting = append(waiting, [2]string{s.ID, pane.ID})
			}
		}
	}
	if changed {
		if err := d.save(next); err != nil {
			for _, term := range connected {
				term.host.disconnect()
			}
			return
		}
	}
	for _, term := range connected {
		d.trackTerminal(term)
	}
	for _, key := range waiting {
		go d.reconnectTerminal(key[0], key[1], nil)
	}
}

func (d *Daemon) reconcileOrphanHosts() {
	items, err := os.ReadDir(d.profile.Root)
	if err != nil {
		return
	}
	for _, item := range items {
		if !strings.HasPrefix(item.Name(), "p-") || !strings.HasSuffix(item.Name(), ".sock.key") {
			continue
		}
		var credential hostCredential
		path := filepath.Join(d.profile.Root, item.Name())
		if readHostJSON(path, &credential) != nil || credential.Pane == "" ||
			hostCredentialPath(ipc.HostProfile(d.profile, credential.Pane)) != path {
			continue
		}
		if sessionOwningPane(&d.state, credential.Session, credential.Pane) != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		term, _, err := attachPTYHost(ctx, d.profile, credential.Session, credential.Pane)
		cancel()
		if err == nil {
			term.retire()
			d.removeTerminalFiles(credential.Pane)
		}
	}
}

func (d *Daemon) reconnectTerminal(session, pane string, old *terminal) {
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-d.stopping:
		return
	case <-timer.C:
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	owner := sessionOwningPane(&d.state, session, pane)
	if d.terminals[pane] != old || owner == nil {
		return
	}
	session = owner.ID
	select {
	case <-d.stopping:
		return
	default:
	}
	next := d.state.Clone()
	s := next.Session(session)
	if current := s.Pane(pane); current != nil {
		recovered, term := d.recoverPane(s, *current)
		if recovered != *current {
			*current = recovered
			_ = d.save(next)
		}
		if term != nil {
			d.trackTerminal(term)
			if old != nil {
				old.mu.Lock()
				old.broadcast(ipc.StreamEnd, nil)
				old.mu.Unlock()
			}
		} else if recovered.Status == model.Running {
			go d.reconnectTerminal(session, pane, old)
		}
	}
}

func (d *Daemon) recoverPane(s *model.Session, previous model.Pane) (model.Pane, *terminal) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	launchSession := previous.LaunchSessionID
	if launchSession == "" {
		launchSession = s.ID
	}
	term, status, err := attachPTYHost(ctx, d.profile, launchSession, previous.ID)
	cancel()
	if err == nil {
		previous.CurrentDir, previous.CurrentDirRemote = status.CWD, status.Remote
		previous.Status = model.Running
		term.agentKind = previous.Command.AgentKind()
		if previous.Agent != "" {
			term.agentKind = previous.Agent
		}
		term.command.line, term.command.agent = status.Command, commandAgent(status.Command)
		return previous, term
	}
	if tab := s.TabForPane(previous.ID); tab != nil && tab.Kind == model.SSHTab && previous.Command.Kind != model.ToolOperation {
		previous.Status = model.Interrupted
		return previous, nil
	}
	_ = readHostJSON(hostStatusPath(d.profile, previous.ID), &status)
	if status.Exited && status.ExitCode >= 0 {
		previous.Status, previous.ExitCode = model.Exited, status.ExitCode
		return previous, nil
	}
	if previous.Status == model.Exited {
		return previous, nil
	}
	// A host with a locked endpoint still owns the PTY, even if its
	// subscription timed out. Never start a second process for that pane.
	release, err := lockHost(ipc.HostProfile(d.profile, previous.ID))
	if err != nil {
		return previous, nil
	}
	release()
	if status.ProcessKey != "" && processKey(status.PID) == status.ProcessKey {
		return previous, nil
	}
	if previous.Command.Kind == model.ToolOperation {
		previous.Status = model.Interrupted
		if previous.InterruptedAt.IsZero() {
			previous.InterruptedAt = time.Now()
		}
		return previous, nil
	}
	if previous.ConversationID != "" {
		if d.state.Settings.RestoreCommands != "ask" {
			if pane, terminal, err := d.startConversationPane(d.state, *s, previous, true); err == nil {
				return pane, terminal
			}
		}
		previous.Status, previous.InterruptedAt = model.Interrupted, time.Now()
		return previous, nil
	}

	dir := s.Dir
	for _, candidate := range []string{status.CWD, previous.CurrentDir, s.Dir} {
		if visible, err := sessionDirectory(candidate); err == nil {
			dir = visible
			break
		}
	}
	command, pending := restoreCommand(previous, status.Command, d.state.Settings)
	if (previous.Agent == model.Codex || previous.Command.AgentKind() == model.Codex) && previous.AgentID != "" {
		key, err := terminalConversationIdentity(previous)
		if err != nil || requireCodexRollout(key) != nil {
			previous.Status, previous.InterruptedAt = model.Interrupted, time.Now()
			return previous, nil
		}
	}
	pane, term, err := d.startPane(s.ID, dir, command, previous.ID, previous.AgentID, s.Name, true, pending)
	if err != nil && (command.Kind == model.AgentTool || command.Kind == model.Claude || command.Kind == model.Codex) {
		pane, term, err = d.startPane(s.ID, dir, model.Command{Kind: model.Shell}, previous.ID, "", s.Name, true, "")
	}
	if err != nil {
		previous.Status, previous.InterruptedAt = model.Interrupted, time.Now()
		return previous, nil
	}
	pane.Name, pane.Command, pane.Agent, pane.AgentID = previous.Name, previous.Command, previous.Agent, previous.AgentID
	return pane, term
}

func (d *Daemon) restoreShellAfterAgentExit(sessionID, paneID string, old *terminal) {
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-d.stopping:
		return
	case <-timer.C:
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	owner := sessionOwningPane(&d.state, sessionID, paneID)
	if d.terminals[paneID] != old || owner == nil {
		return
	}
	sessionID = owner.ID
	select {
	case <-d.stopping:
		return
	default:
	}
	next := d.state.Clone()
	session := next.Session(sessionID)
	pane := session.Pane(paneID)
	dir := session.Dir
	if current, err := sessionDirectory(pane.CurrentDir); err == nil && !pane.CurrentDirRemote {
		dir = current
	}
	_, term, err := d.startPane(sessionID, dir, model.Command{Kind: model.Shell}, paneID, "", session.Name, true, "")
	if err != nil {
		pane.Status, pane.ExitCode = model.Exited, old.host.code
		_ = d.save(next)
		return
	}
	pane.LaunchSessionID = ""
	pane.Status, pane.CurrentDir, pane.ExitCode = model.Running, dir, 0
	if err := d.save(next); err != nil {
		term.retire()
		return
	}
	d.trackTerminal(term)
	old.mu.Lock()
	old.broadcast(ipc.StreamEnd, nil)
	old.mu.Unlock()
}

func recoveryCommandLine(line string) string {
	line = strings.TrimSpace(line)
	if len(line) > 4096 || !utf8.ValidString(line) || strings.ContainsFunc(line, unicode.IsControl) {
		return ""
	}
	return line
}

func restoreCommand(pane model.Pane, previous string, settings model.Settings) (model.Command, string) {
	switch pane.Command.Kind {
	case model.AgentTool:
		kind := pane.Command.AgentKind()
		if kind == model.Claude || kind == model.Codex {
			if settings.RestoreCommands != "ask" {
				return pane.Command, ""
			}
			return restoreAgent(kind, pane.AgentID, settings.RestoreCommands)
		}
		return model.Command{Kind: model.Shell}, ""
	case model.Claude, model.Codex:
		return restoreAgent(pane.Command.Kind, pane.AgentID, settings.RestoreCommands)
	}
	if agent := pane.Agent; (agent == model.Claude || agent == model.Codex) &&
		(commandAgent(previous) == agent || pane.Command.Kind == model.Custom && commandAgent(pane.Command.Text) == agent) {
		return restoreAgent(agent, pane.AgentID, settings.RestoreCommands)
	}
	line := recoveryCommandLine(previous)
	if line == "" && pane.Command.Kind == model.Custom {
		line = recoveryCommandLine(pane.Command.Text)
	}
	if settings.RestoreCommands == "all" && safeAutomaticCommand(line, settings.ExcludeRestore) {
		return model.Command{Kind: model.Custom, Text: line}, ""
	}
	return model.Command{Kind: model.Shell}, line
}

func restoreAgent(kind model.CommandKind, id, mode string) (model.Command, string) {
	if mode != "ask" {
		return model.Command{Kind: kind}, ""
	}
	var line string
	if kind == model.Claude {
		line = "claude --continue"
		if validAgentID(id) {
			line = "claude --resume " + id
		}
	} else {
		line = "codex resume --last"
		if validAgentID(id) {
			line = "codex resume " + id
		}
	}
	return model.Command{Kind: model.Shell}, line
}

func safeAutomaticCommand(line string, excluded []string) bool {
	fields := strings.Fields(line)
	if len(fields) < 2 || strings.ContainsAny(line, ";|&<>$\\'\"*?(){}[]!") || strings.ContainsRune(line, 96) {
		return false
	}
	for _, name := range excluded {
		if name = strings.TrimSpace(name); name != "" && (line == name || strings.HasPrefix(line, name+" ")) {
			return false
		}
	}
	switch fields[0] {
	case "npm", "pnpm", "yarn", "bun":
		return len(fields) == 2 && fields[1] == "dev" || len(fields) == 3 && fields[1] == "run" && fields[2] == "dev"
	case "tail":
		return len(fields) == 3 && fields[1] == "-f" && !strings.HasPrefix(fields[2], "-")
	case "make":
		return len(fields) == 2 && (fields[1] == "dev" || fields[1] == "watch" || fields[1] == "serve")
	}
	return false
}

func (d *Daemon) clearTerminalHistory() error {
	if !d.hosted {
		return errors.New("terminal history is not managed by this daemon")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	next.Settings.HistoryEpoch++
	if err := savePolicy(d.profile, next.Settings, true); err != nil {
		return err
	}
	return d.save(next)
}

func (d *Daemon) removeTerminalFiles(pane string) {
	if !d.hosted {
		return
	}
	_ = os.Remove(historyFile(d.profile, pane))
	_ = os.Remove(hostStatusPath(d.profile, pane))
}

// sweepStaleHostLocks removes host lock files left by hosts that exited.
// A host keeps its lock open for its whole life, so a lock that can be
// taken, with no socket or credential beside it, belongs to nobody. Runs
// before the daemon starts any host.
func (d *Daemon) sweepStaleHostLocks() {
	items, err := os.ReadDir(d.profile.Root)
	if err != nil {
		return
	}
	for _, item := range items {
		name := item.Name()
		socket, ok := strings.CutSuffix(name, ".lock")
		if !ok || !strings.HasSuffix(socket, ".sock") || !(strings.HasPrefix(name, "p-") || strings.HasPrefix(name, "c-")) || !item.Type().IsRegular() {
			continue
		}
		if fileExists(filepath.Join(d.profile.Root, socket)) || fileExists(filepath.Join(d.profile.Root, socket+".key")) {
			continue
		}
		path := filepath.Join(d.profile.Root, name)
		release, err := lockHostFile(path, false)
		if err != nil {
			continue
		}
		if runtime.GOOS == "windows" {
			release() // Windows cannot delete a file that is still open.
			_ = os.Remove(path)
		} else {
			_ = os.Remove(path)
			release()
		}
	}
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
