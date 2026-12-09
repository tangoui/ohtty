package daemon

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

const aiSessionsURI = "ohtty://sessions"
const aiPanePrefix = "ohtty://pane/"
const aiOutputSuffix = "/output"

type aiResourceInfo struct {
	URI      string `json:"uri"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType"`
}

type aiPaneInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	Directory string `json:"directory"`
	Agent     string `json:"agent,omitempty"`
	Status    string `json:"status"`
}

type aiTabInfo struct {
	ID    string        `json:"id"`
	Name  string        `json:"name,omitempty"`
	Kind  model.TabKind `json:"kind"`
	Host  string        `json:"host"`
	Panes []aiPaneInfo  `json:"panes"`
}

type aiSessionInfo struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Group     string      `json:"group,omitempty"`
	Directory string      `json:"directory"`
	Host      string      `json:"host"`
	Tabs      []aiTabInfo `json:"tabs"`
}

func (d *Daemon) aiSessions(filter string) ipc.AIResult {
	d.mu.Lock()
	defer d.mu.Unlock()
	sessions := make([]aiSessionInfo, 0, len(d.state.Sessions))
	for _, session := range d.state.Sessions {
		if filter != "" && filter != session.ID {
			continue
		}
		entry := aiSessionInfo{ID: session.ID, Name: session.Name, Group: session.GroupID,
			Directory: session.Dir, Host: session.HostID, Tabs: make([]aiTabInfo, 0, len(session.Tabs))}
		for _, tab := range session.Tabs {
			host := session.HostID
			if tab.HostID != "" {
				host = tab.HostID
			}
			if ssh := d.state.SSHHost(host); ssh != nil {
				host = ssh.Name
			}
			info := aiTabInfo{ID: tab.ID, Name: tab.Name, Kind: tab.Kind, Host: host, Panes: make([]aiPaneInfo, 0, len(tab.Panes))}
			for _, pane := range tab.Panes {
				directory := pane.CurrentDir
				if directory == "" && tab.HostID == "" {
					directory = session.Dir
				}
				agent := pane.Agent
				if agent == "" && pane.Command.Kind != model.Shell && pane.Command.Kind != model.Custom {
					agent = pane.Command.AgentKind()
				}
				status := "running"
				if live := d.terminals[pane.ID]; live != nil {
					live.mu.Lock()
					if live.aiTerminal.idle {
						status = "idle"
					}
					live.mu.Unlock()
				}
				if pane.Status == model.Exited || pane.Status == model.Interrupted {
					status = "exited"
				}
				if d.state.Attention.Latest[pane.ID].Unread {
					status = "attention"
				}
				info.Panes = append(info.Panes, aiPaneInfo{pane.ID, pane.Name, directory, string(agent), status})
			}
			entry.Tabs = append(entry.Tabs, info)
		}
		sessions = append(sessions, entry)
	}
	if filter != "" && len(sessions) == 0 {
		return aiError("not_found", "session is unavailable")
	}
	return aiData(struct {
		Groups   []model.Group   `json:"groups"`
		Sessions []aiSessionInfo `json:"sessions"`
	}{d.state.Groups, sessions})
}

func (d *Daemon) aiResources() []aiResourceInfo {
	d.mu.Lock()
	defer d.mu.Unlock()
	resources := []aiResourceInfo{{aiSessionsURI, "ohtty sessions", "application/json"}}
	for _, session := range d.state.Sessions {
		for _, pane := range session.AllPanes() {
			if d.terminals[pane.ID] != nil {
				resources = append(resources, aiResourceInfo{aiPanePrefix + pane.ID + aiOutputSuffix, "Terminal " + pane.ID, "text/plain"})
			}
		}
	}
	return resources
}

func (d *Daemon) aiResource(uri string) ipc.AIResult {
	if uri == aiSessionsURI {
		return d.aiSessions("")
	}
	pane := aiResourcePane(uri)
	if pane == "" {
		return aiError("not_found", "resource not found")
	}
	return d.aiRead(pane, 400, "")
}

func aiResourcePane(uri string) string {
	pane, ok := strings.CutPrefix(uri, aiPanePrefix)
	pane, suffix := strings.CutSuffix(pane, aiOutputSuffix)
	if !ok || !suffix || strings.ContainsAny(pane, "/?#%") {
		return ""
	}
	return pane
}

func (d *Daemon) aiRead(pane string, lines int, after string) ipc.AIResult {
	d.mu.Lock()
	term := d.terminals[pane]
	d.mu.Unlock()
	if term == nil {
		return aiError("not_found", "terminal is unavailable")
	}
	output, err := term.aiRead(lines, after)
	if err != nil {
		return aiError("history_unavailable", err.Error())
	}
	return aiData(output)
}

func (d *Daemon) callAI(ctx context.Context, p aiPrincipal, call ipc.AICall) ipc.AIResult {
	switch call.Tool {
	case "list_sessions", "get_attention":
		var args struct {
			Session string `json:"session"`
		}
		if err := decodeAIArgs(call.Args, &args); err != nil {
			return aiError("invalid_arguments", err.Error())
		}
		if call.Tool == "list_sessions" {
			return d.aiSessions(args.Session)
		}
		events := make([]model.AttentionEvent, 0)
		for _, event := range d.Attention().Unread() {
			if args.Session == "" || args.Session == event.SessionID {
				event.DeliveredID = ""
				event.ToolUseID = ""
				events = append(events, event)
			}
		}
		return aiData(events)
	case "read_terminal":
		var args struct {
			Pane  string `json:"pane"`
			Lines *int   `json:"lines"`
			After string `json:"after_command"`
		}
		if err := decodeAIArgs(call.Args, &args); err != nil {
			return aiError("invalid_arguments", err.Error())
		}
		if args.Pane == "" {
			args.Pane = p.pane
		}
		if args.Pane == "" {
			return aiError("invalid_arguments", "pane is required for external clients")
		}
		lines := 400
		if args.Lines != nil {
			lines = *args.Lines
		}
		if lines < 1 || lines > 2000 || len(args.After) > 4096 {
			return aiError("invalid_arguments", "lines must be between 1 and 2000 and command selectors at most 4096 bytes")
		}
		return d.aiRead(args.Pane, lines, args.After)
	case "wait_for":
		var args aiWaitArgs
		if err := decodeAIArgs(call.Args, &args); err != nil {
			return aiError("invalid_arguments", err.Error())
		}
		if args.Pane == "" {
			args.Pane = p.pane
		}
		return d.aiWait(ctx, args)
	case "git_status":
		var args struct {
			Session string `json:"session"`
			Pane    string `json:"pane"`
		}
		if err := decodeAIArgs(call.Args, &args); err != nil {
			return aiError("invalid_arguments", err.Error())
		}
		if args.Pane == "" && args.Session == "" {
			args.Pane, args.Session = p.pane, p.session
		}
		return d.aiGitStatus(ctx, args.Session, args.Pane)
	default:
		if isAIWriteTool(call.Tool) {
			return d.aiWriteTool(ctx, p, call)
		}
		return aiError("unknown_tool", "unknown tool: "+call.Tool)
	}
}

func isAIWriteTool(name string) bool {
	switch name {
	case "open_tab", "split_pane", "run_command", "send_keys", "focus", "notify_user", "create_session", "rename", "close":
		return true
	}
	return false
}

type aiWaitArgs struct {
	Pane      string `json:"pane"`
	Until     string `json:"until"`
	Text      string `json:"text"`
	CommandID uint64 `json:"command_id"`
	TimeoutMS *int   `json:"timeout_ms"`
}

func (d *Daemon) aiWait(ctx context.Context, a aiWaitArgs) ipc.AIResult {
	if a.Pane == "" || (a.Until != "text" && a.Until != "idle" && a.Until != "exit") || (a.Until == "text" && (a.Text == "" || len(a.Text) > 4096)) {
		return aiError("invalid_arguments", "wait_for requires a pane and a text, exit or idle condition")
	}
	timeout := 30000
	if a.TimeoutMS != nil {
		timeout = *a.TimeoutMS
	}
	if timeout < 1 || timeout > 600000 {
		return aiError("invalid_arguments", "timeout_ms must be between 1 and 600000")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	defer cancel()
	d.mu.Lock()
	term := d.terminals[a.Pane]
	d.mu.Unlock()
	if term == nil {
		return aiError("not_found", "terminal is unavailable")
	}
	for {
		term.mu.Lock()
		result := term.aiWaitCondition(a)
		stopped := term.stopped || term.retired
		change := term.watchAIChangeLocked()
		term.mu.Unlock()
		if result != nil {
			return aiData(result)
		}
		if stopped {
			return aiError("not_found", "terminal closed while waiting")
		}
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return aiError("timeout", "terminal wait timed out")
			}
			return aiError("cancelled", "terminal wait cancelled")
		case <-change:
		}
	}
}

func (t *terminal) aiWaitCondition(a aiWaitArgs) map[string]any {
	result := map[string]any{"pane": a.Pane, "matched": a.Until}
	switch a.Until {
	case "text":
		screen, _ := t.aiReadLocked(2000, "")
		if strings.Contains(screen.Text, a.Text) {
			return result
		}
	case "idle":
		if t.aiTerminal.idle {
			return result
		}
	case "exit":
		for i := len(t.aiTerminal.recent) - 1; i >= 0; i-- {
			cmd := t.aiTerminal.recent[i]
			if cmd.HasExitCode && (a.CommandID == cmd.ID || a.CommandID == 0 && t.aiTerminal.running == nil && t.aiTerminal.reserved == nil) {
				result["command_id"], result["exit_code"] = cmd.ID, cmd.ExitCode
				return result
			}
		}
	}
	return nil
}

func (d *Daemon) aiGitStatus(ctx context.Context, sessionID, paneID string) ipc.AIResult {
	req := ipc.Control{Op: "gitStatus", SessionID: sessionID, PaneID: paneID}
	d.mu.Lock()
	if paneID != "" {
		found := false
		for _, session := range d.state.Sessions {
			if tab := session.TabForPane(paneID); tab != nil && (sessionID == "" || session.ID == sessionID) {
				req.SessionID, req.TabID, found = session.ID, tab.ID, true
				break
			}
		}
		if !found {
			d.mu.Unlock()
			return aiError("not_found", "pane is unavailable in this session")
		}
	} else if session := d.state.Session(sessionID); session != nil {
		// Without a pane argument, read the session's own directory.
		req.Inspect.UseSessionDir = true
		req.TabID = "-"
	} else {
		d.mu.Unlock()
		return aiError("invalid_arguments", "a valid session or pane is required")
	}
	d.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var repo gitRepository
	var err error
	if req.PaneID != "" {
		if terminal, host, dir := d.findRemoteHost(req); host != "" {
			if terminal == nil || terminal.host == nil {
				return aiError("git", "SSH terminal is unavailable")
			}
			repo, err = remoteRepository(ctx, terminal, dir)
			if err != nil {
				return aiError("git", err.Error())
			}
			return aiGitResult(ctx, repo)
		}
	}
	root, info, err := d.openInspectionRoot(req)
	if err != nil {
		return aiError("git", err.Error())
	}
	defer root.Close()
	repo, err = openGit(ctx, info.Path)
	if err != nil {
		return aiError("git", err.Error())
	}
	return aiGitResult(ctx, repo)
}

func aiGitResult(ctx context.Context, repo gitRepository) ipc.AIResult {
	status, err := repo.status(ctx)
	if err != nil {
		return aiError("git", err.Error())
	}
	type change struct {
		Path     string `json:"path"`
		Previous string `json:"previous,omitempty"`
		Index    string `json:"index,omitempty"`
		Worktree string `json:"worktree,omitempty"`
	}
	result := struct {
		Repository bool     `json:"repository"`
		Branch     string   `json:"branch"`
		Changes    []change `json:"changes"`
		Added      int      `json:"added"`
		Removed    int      `json:"removed"`
	}{Repository: status.Repository, Branch: status.Branch, Changes: make([]change, 0, len(status.Changes))}
	if status.Repository {
		guard, err := repo.filterOverrides(ctx)
		if err != nil {
			return aiError("git", err.Error())
		}
		repo.config = guard
		for _, staged := range []bool{false, true} {
			args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--numstat", "-z"}
			if staged {
				args = append(args, "--cached")
			}
			out, err := repo.run(ctx, nil, gitOutputMax, append(args, "--", ".")...)
			if err != nil {
				return aiError("git", err.Error())
			}
			for row := range strings.SplitSeq(string(out), "\x00") {
				fields := strings.SplitN(row, "\t", 3)
				if len(fields) == 3 {
					added, _ := strconv.Atoi(fields[0])
					removed, _ := strconv.Atoi(fields[1])
					result.Added += added
					result.Removed += removed
				}
			}
		}
	}
	for _, file := range status.Changes {
		result.Changes = append(result.Changes, change{filepath.ToSlash(string(file.Path)), filepath.ToSlash(string(file.Previous)), file.Index, file.Worktree})
	}
	return aiData(result)
}
