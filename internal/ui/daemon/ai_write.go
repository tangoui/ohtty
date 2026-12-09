package daemon

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

type aiWriteArgs struct {
	Session   string   `json:"session"`
	Tab       string   `json:"tab"`
	Pane      string   `json:"pane"`
	Kind      string   `json:"kind"`
	Direction string   `json:"direction"`
	Directory string   `json:"directory"`
	Agent     string   `json:"agent"`
	Command   string   `json:"command"`
	Text      string   `json:"text"`
	Keys      []string `json:"keys"`
	Name      string   `json:"name"`
	Message   string   `json:"message"`
	TimeoutMS *int     `json:"timeout_ms"`
}

type aiTarget struct {
	session, tab, pane, name, directory, host, production string
	term                                                  *terminal
	layout                                                string
	inputGeneration                                       uint64
	foreground                                            bool
	shell                                                 bool
}

func (d *Daemon) aiResolveTargetLocked(p aiPrincipal, tool string, args aiWriteArgs) (aiTarget, ipc.AIResult) {
	if tool == "create_session" {
		return aiTarget{directory: args.Directory}, ipc.AIResult{}
	}
	if args.Session == "" && args.Tab == "" && args.Pane == "" {
		args.Session = p.session
		switch tool {
		case "run_command", "send_keys", "split_pane", "focus", "notify_user":
			args.Pane = p.pane
		}
	}
	var session *model.Session
	var tab *model.Tab
	for index := range d.state.Sessions {
		candidate := &d.state.Sessions[index]
		if args.Session != "" && args.Session != candidate.ID {
			continue
		}
		if args.Pane != "" {
			tab = candidate.TabForPane(args.Pane)
			if tab == nil || args.Tab != "" && tab.ID != args.Tab {
				continue
			}
		} else if args.Tab != "" {
			tab = candidate.Tab(args.Tab)
			if tab == nil {
				continue
			}
		} else if args.Session == "" {
			break
		} else {
			tab = candidate.Tab(candidate.ActiveTab)
		}
		session = candidate
		break
	}
	if session == nil {
		return aiTarget{}, aiError("not_found", "target does not exist or the IDs do not agree")
	}
	target := aiTarget{session: session.ID, name: session.Name, directory: session.Dir, pane: args.Pane}
	if args.Pane == "" && (tool == "split_pane" || tool == "run_command" || tool == "send_keys") {
		return aiTarget{}, aiError("invalid_arguments", "provide a pane ID")
	}
	if tab != nil {
		target.tab, target.host = tab.ID, tab.HostID
		if tab.Directory != "" {
			target.directory = tab.Directory
		}
	}
	if host := d.state.SSHHost(target.host); host != nil && host.Production {
		target.production = host.Name
	}
	if pane := session.Pane(target.pane); pane != nil {
		if pane.CurrentDir != "" && (target.host != "") == pane.CurrentDirRemote {
			target.directory = pane.CurrentDir
		}
		target.foreground = pane.Foreground != "" || target.host == "" && pane.Command.Kind != model.Shell
		target.shell = pane.Command.Kind == model.Shell
		target.term = d.terminals[pane.ID]
		if target.term != nil && (tool == "run_command" || tool == "send_keys") {
			target.term.mu.Lock()
			target.inputGeneration = target.term.aiTerminal.userGeneration
			target.foreground = target.foreground || !target.term.aiTerminal.idle
			target.term.mu.Unlock()
		}
	}
	if tool == "close" {
		var layout strings.Builder
		for _, child := range session.Tabs {
			if args.Tab != "" && child.ID != args.Tab || args.Pane != "" && child.ID != target.tab {
				continue
			}
			fmt.Fprintf(&layout, "%s/%s:", child.ID, child.HostID)
			for _, pane := range child.Panes {
				fmt.Fprintf(&layout, "%s:%p,", pane.ID, d.terminals[pane.ID])
			}
		}
		target.layout = layout.String()
	}
	return target, ipc.AIResult{}
}

func aiActionControl(tool string, args aiWriteArgs, target aiTarget) (ipc.Control, string, error) {
	control := ipc.Control{SessionID: target.session, TabID: target.tab, PaneID: target.pane}
	if tool == "close" {
		switch {
		case args.Pane != "":
			control.Op = "closePane"
		case args.Tab != "":
			control.Op, control.IDs = "closeTabs", []string{target.tab}
		default:
			control.Op = "closeSession"
		}
		return control, "", nil
	}
	if tool == "rename" {
		control.Op, control.Name = "renameSession", strings.TrimSpace(args.Name)
		if args.Tab != "" {
			control.Op = "renameTab"
		}
		if args.Pane != "" || control.Name == "" || len(control.Name) > 256 || !aiPrintable(control.Name) {
			return control, "", fmt.Errorf("provide a valid session or tab name")
		}
		return control, "", nil
	}
	directory := target.directory
	if args.Directory != "" {
		directory = args.Directory
	}
	control.Command.Kind = model.Shell
	if args.Agent != "" {
		if _, ok := agent.Lookup(agent.ID(args.Agent)); !ok {
			return control, "", fmt.Errorf("unknown terminal agent")
		}
		control.Command.Kind, control.Command.AgentName = model.AgentTool, agent.ID(args.Agent)
	}
	if tool == "create_session" {
		control.Op, control.Dir, control.Name = "create", directory, args.Name
		if !filepath.IsAbs(directory) || len(args.Name) > 256 || !aiPrintable(args.Name) {
			return control, "", fmt.Errorf("provide an absolute directory and a valid session name")
		}
		return control, "", nil
	}
	switch args.Kind {
	case "", "shell", "agent":
		if (args.Kind == "agent") != (args.Agent != "") || args.Command != "" && args.Kind == "agent" {
			return control, "", fmt.Errorf("provide an agent for an agent terminal or a command for a shell")
		}
	case "files", "git":
		if args.Agent != "" || args.Command != "" {
			return control, "", fmt.Errorf("this pane kind does not accept an agent or command")
		}
		control.TabKind = model.FilesTab
		if args.Kind == "git" {
			control.TabKind = model.GitTab
		}
	default:
		return control, "", fmt.Errorf("unknown pane kind")
	}
	if target.host != "" && control.Command.Kind == model.AgentTool {
		return control, "", fmt.Errorf("remote agent launch requires the SSH agent catalog")
	}
	if tool == "split_pane" {
		control.Op = "split"
		switch args.Direction {
		case "", "right":
			control.Direction = model.Across
		case "left":
			control.Direction, control.Active = model.Across, true
		case "down":
			control.Direction = model.Down
		case "up":
			control.Direction, control.Active = model.Down, true
		default:
			return control, "", fmt.Errorf("unknown split direction")
		}
	} else if control.TabKind != "" {
		control.Op = "aiInspectionTab"
	} else if target.host != "" {
		control.Op, control.Name, control.Dir = "createSSHTab", target.host, directory
	} else {
		control.Op = "createTab"
	}
	control.GroupID = target.host
	return control, directory, nil
}

func (d *Daemon) aiWriteTool(ctx context.Context, p aiPrincipal, call ipc.AICall) ipc.AIResult {
	d.mu.Lock()
	if p.pane == "" && !d.aiWrite.external[p.id] {
		d.mu.Unlock()
		return aiError("read_only", "external AI has read-only access")
	}
	if !d.aiPrincipalAliveLocked(p) {
		d.mu.Unlock()
		return aiError("permission_denied", "client identity is no longer available")
	}
	var args aiWriteArgs
	if err := decodeAIArgs(call.Args, &args); err != nil {
		d.mu.Unlock()
		return aiError("invalid_arguments", err.Error())
	}
	target, result := d.aiResolveTargetLocked(p, call.Tool, args)
	if result.Code != "" {
		d.mu.Unlock()
		return result
	}
	timeout, ok := aiTimeout(args.TimeoutMS)
	if !ok || len(args.Command) > 16<<10 || !aiPrintable(args.Command) ||
		(call.Tool == "run_command" && strings.TrimSpace(args.Command) == "") ||
		(call.Tool == "notify_user" && model.SafeSummary(args.Message) == "") {
		d.mu.Unlock()
		return aiError("invalid_arguments", "provide valid text and a timeout between 1 and 600000 ms")
	}
	var control ipc.Control
	var directory string
	var input []byte
	var err error
	switch call.Tool {
	case "send_keys":
		input, err = aiKeyBytes(args.Text, args.Keys)
	case "run_command":
		input = []byte(args.Command + "\r")
	case "focus", "notify_user":
	default:
		control, directory, err = aiActionControl(call.Tool, args, target)
	}
	if err != nil {
		d.mu.Unlock()
		return aiError("invalid_arguments", err.Error())
	}
	if (call.Tool == "send_keys" || call.Tool == "run_command") && target.term == nil {
		d.mu.Unlock()
		return aiError("not_found", "terminal is unavailable")
	}
	if call.Tool == "run_command" && !target.shell {
		d.mu.Unlock()
		return aiError("terminal_busy", "run_command requires a shell at a clean prompt")
	}
	key := p.id + "/" + target.session
	permissions := d.aiWritePermissionLocked(p, target, key, call.Tool, args.Command != "")
	decision := authorizeAI(permissions)
	if decision == aiDeny {
		d.mu.Unlock()
		return aiError("permission_denied", "AI control policy denies this operation")
	}
	policy := d.aiWrite.policyRevision
	approval := ""
	if decision != aiAllow {
		detail := ""
		switch {
		case args.Command != "":
			detail = model.SafeSummary(args.Command)
		case len(args.Keys) != 0:
			detail = model.SafeSummary(strings.Join(args.Keys, ", "))
		case args.Text != "":
			detail = model.SafeSummary(args.Text)
		case args.Name != "":
			detail = model.SafeSummary(args.Name)
		}
		if directory == "" {
			directory = target.directory
		}
		pending, err := d.newAIApprovalLocked(p, target, call.Tool, decision, detail, directory)
		if err != nil {
			d.mu.Unlock()
			return aiError("busy", err.Error())
		}
		d.mu.Unlock()
		approval = d.waitAIApproval(ctx, pending, p, target, call.Tool, args)
		d.mu.Lock()
	}
	select {
	case <-ctx.Done():
		d.mu.Unlock()
		return aiError("cancelled", "request cancelled")
	default:
	}
	if decision != aiAllow && approval != "once" && approval != "session" {
		d.mu.Unlock()
		if approval == "expired" {
			return aiError("timeout", "approval expired")
		}
		return aiError("denied", "approval was denied or withdrawn")
	}
	if len(input) != 0 {
		target.term.mu.Lock()
		delay := time.Until(target.term.aiTerminal.lastUserInput.Add(aiUserInputDelay))
		target.term.mu.Unlock()
		if delay > 0 {
			d.mu.Unlock()
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return aiError("cancelled", "request cancelled while waiting for user input")
			}
			d.mu.Lock()
		}
	}
	now, result := d.aiResolveTargetLocked(p, call.Tool, args)
	if result.Code != "" || now != target {
		d.mu.Unlock()
		return aiError("target_changed", "the target or its terminal input changed")
	}
	current := d.aiWritePermissionLocked(p, target, key, call.Tool, args.Command != "")
	if ctx.Err() != nil || !d.state.Settings.AIControl || policy != d.aiWrite.policyRevision ||
		!d.aiPrincipalAliveLocked(p) || authorizeAI(current) == aiDeny ||
		approval == "" && authorizeAI(current) != aiAllow || current.external && !current.granted {
		d.mu.Unlock()
		return aiError("permission_denied", "AI control authorization changed")
	}
	if approval == "session" {
		if d.aiWrite.grants == nil {
			d.aiWrite.grants = make(map[string]aiGrant)
		}
		d.aiWrite.grants[key] = aiGrant{id: rand.Text(), principal: p, session: target.session}
	}
	return d.commitAIActionLocked(ctx, p, target, call.Tool, args, control, directory, input, timeout, policy)
}

func (d *Daemon) aiWritePermissionLocked(p aiPrincipal, target aiTarget, key, tool string, startup bool) aiPermission {
	_, granted := d.aiWrite.grants[key]
	if p.pane == "" {
		granted = d.aiWrite.external[p.id]
	}
	highRisk := tool == "close" || (tool == "send_keys" || tool == "run_command" || startup) && target.production != "" ||
		tool == "send_keys" && target.foreground
	return aiPermission{external: p.pane == "", granted: granted, highRisk: highRisk,
		sameSession: p.pane != "" && (target.session == "" || p.session == target.session),
		confirmSame: d.state.Settings.AIConfirmSame, denyCross: d.state.Settings.AIDenyCross}
}

func (d *Daemon) waitAIApproval(ctx context.Context, pending *aiPending, p aiPrincipal, target aiTarget, tool string, args aiWriteArgs) string {
	timer := time.NewTimer(time.Until(pending.card.Expires))
	defer timer.Stop()
	check := time.NewTicker(250 * time.Millisecond)
	defer check.Stop()
	reason := "cancelled"
	for {
		select {
		case decision := <-pending.reply:
			return decision
		case <-ctx.Done():
		case <-timer.C:
			reason = "expired"
		case <-check.C:
			d.mu.Lock()
			live, result := d.aiResolveTargetLocked(p, tool, args)
			ok := result.Code == "" && live == target && d.aiPrincipalAliveLocked(p) && d.state.Settings.AIControl
			d.mu.Unlock()
			if ok {
				continue
			}
		}
		d.mu.Lock()
		if d.aiWrite.pending[pending.card.ID] == pending {
			d.resolveAIApprovalLocked(pending, reason)
		}
		d.mu.Unlock()
		return <-pending.reply
	}
}

func (d *Daemon) commitAIActionLocked(ctx context.Context, p aiPrincipal, target aiTarget, tool string, args aiWriteArgs, control ipc.Control, directory string, input []byte, timeout time.Duration, policy uint64) ipc.AIResult {
	switch tool {
	case "focus":
		locate := d.aiWrite.locate
		if locate == nil {
			d.aiWrite.focus = ipc.AIFocus{Sequence: d.aiWrite.focus.Sequence + 1, Session: target.session, Tab: target.tab, Pane: target.pane}
		}
		d.mu.Unlock()
		if locate != nil {
			if err := locate(target.session, target.tab, target.pane); err != nil {
				return aiError("operation_failed", err.Error())
			}
		}
		return aiData(map[string]string{"session": target.session, "tab": target.tab, "pane": target.pane})
	case "notify_user":
		next := d.state.Clone()
		next.Attention.Publish(model.AttentionEvent{Key: "ai-" + rand.Text(), SessionID: target.session, TabID: target.tab,
			PaneID: target.pane, Reason: model.TerminalNotice, Source: p.name, Summary: model.SafeSummary(args.Message), At: time.Now()}, false)
		err := d.saveAttention(next, true)
		d.mu.Unlock()
		if err != nil {
			return aiError("operation_failed", err.Error())
		}
		return aiData(map[string]bool{"notified": true})
	case "send_keys", "run_command":
		term := target.term
		term.mu.Lock()
		if term.aiTerminal.userGeneration != target.inputGeneration {
			term.mu.Unlock()
			d.mu.Unlock()
			return aiError("target_changed", "the user typed in the terminal")
		}
		id, code := term.enqueueAILocked(input, args.Command)
		term.mu.Unlock()
		if code != "" {
			d.mu.Unlock()
			return aiError(code, "terminal is unavailable for AI input")
		}
		done := d.aiBeginActivityLocked(term, p.name)
		d.mu.Unlock()
		defer done()
		if tool == "send_keys" {
			return aiData(map[string]bool{"queued": true})
		}
		return term.waitAICommand(ctx, id, timeout)
	}
	result := d.mutateLocked(control, directory, false)
	term := d.terminals[result.PaneID]
	var done func()
	if result.Error == "" && (tool == "split_pane" || tool == "open_tab" || tool == "create_session") && term != nil {
		done = d.aiBeginActivityLocked(term, p.name)
	}
	d.mu.Unlock()
	if done != nil {
		defer done()
	}
	if result.Error != "" {
		return aiError("operation_failed", result.Error)
	}
	if args.Command != "" && (tool == "split_pane" || tool == "open_tab") && term != nil {
		started := d.aiStartCommand(ctx, term, p, result.SessionID, target.production, args.Command, timeout, policy)
		if started.Code != "" {
			started.Data = aiData(map[string]string{"session": result.SessionID, "tab": result.TabID, "pane": result.PaneID}).Data
			return started
		}
	}
	return aiData(map[string]string{"session": result.SessionID, "tab": result.TabID, "pane": result.PaneID})
}

func (d *Daemon) aiStartCommand(ctx context.Context, term *terminal, p aiPrincipal, session, production, command string, timeout time.Duration, policy uint64) ipc.AIResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		d.mu.Lock()
		target, result := d.aiResolveTargetLocked(p, "run_command", aiWriteArgs{Pane: term.paneID})
		if ctx.Err() != nil || result.Code != "" || target.term != term || target.session != session || target.production != production ||
			!d.state.Settings.AIControl || d.aiWrite.policyRevision != policy || !d.aiPrincipalAliveLocked(p) ||
			p.pane == "" && !d.aiWrite.external[p.id] {
			d.mu.Unlock()
			return aiError("target_changed", "startup command authorization changed")
		}
		term.mu.Lock()
		changed := term.watchAIChangeLocked()
		var id uint64
		code := "terminal_busy"
		if term.aiTerminal.userGeneration == 0 {
			id, code = term.enqueueAILocked([]byte(command+"\r"), command)
		}
		term.mu.Unlock()
		d.mu.Unlock()
		if code == "" {
			return aiData(map[string]uint64{"command_id": id})
		}
		if code != "terminal_busy" || target.inputGeneration != 0 {
			return aiError(code, "new terminal is unavailable for startup command")
		}
		select {
		case <-ctx.Done():
			return aiError("timeout", "new terminal did not report a clean prompt")
		case <-changed:
		}
	}
}

func aiTimeout(ms *int) (time.Duration, bool) {
	if ms == nil {
		return 30 * time.Second, true
	}
	return time.Duration(*ms) * time.Millisecond, *ms >= 1 && *ms <= 600000
}

func (t *terminal) waitAICommand(ctx context.Context, id uint64, timeout time.Duration) ipc.AIResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result := func(code, message string) ipc.AIResult {
		reply := aiError(code, message)
		reply.Data = aiData(map[string]uint64{"command_id": id}).Data
		return reply
	}
	for {
		t.mu.Lock()
		for _, cmd := range t.aiTerminal.recent {
			if cmd.ID == id {
				output, err := t.aiReadLocked(2000, strconv.FormatUint(id, 10))
				t.mu.Unlock()
				if !cmd.HasExitCode {
					return result("conflict", "shell did not report an exit status")
				}
				return aiData(struct {
					aiTerminalOutput
					ExitCode int `json:"exit_code"`
				}{aiTerminalOutput{Text: output.Text, CommandID: id, Truncated: err != nil || output.Truncated}, cmd.ExitCode})
			}
		}
		if (t.aiTerminal.reserved == nil || t.aiTerminal.reserved.ID != id) &&
			(t.aiTerminal.running == nil || t.aiTerminal.running.ID != id) {
			t.mu.Unlock()
			return result("conflict", "shell did not report the submitted command")
		}
		changed := t.watchAIChangeLocked()
		closed := t.stopped || t.retired
		t.mu.Unlock()
		if closed {
			return result("not_found", "terminal closed before the command completed")
		}
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return result("timeout", "command is still running")
			}
			return result("cancelled", "command wait cancelled")
		case <-changed:
		}
	}
}

func (d *Daemon) auditAICall(at time.Time, p aiPrincipal, call ipc.AICall, result ipc.AIResult) {
	tool := call.Tool
	if call.Method == "read" {
		tool = "resources/read"
	} else if !isAIWriteTool(tool) && tool != "list_sessions" && tool != "read_terminal" &&
		tool != "get_attention" && tool != "wait_for" && tool != "git_status" {
		tool = "unknown"
	}
	target := p.pane
	var args aiWriteArgs
	_ = json.Unmarshal(call.Args, &args)
	d.mu.Lock()
	for _, session := range d.state.Sessions {
		if session.Pane(args.Pane) != nil {
			target = args.Pane
			break
		}
		if session.ID == args.Session || session.Tab(args.Tab) != nil {
			target = session.ID
			break
		}
	}
	d.mu.Unlock()
	if call.Method == "read" {
		target = aiResourcePane(call.URI)
	}
	outcome := result.Code
	if outcome == "" {
		outcome = "ok"
	}
	n := len(args.Command) + len(args.Text) + len(args.Message)
	for _, key := range args.Keys {
		n += len(key)
	}
	if tool == "read_terminal" || tool == "resources/read" {
		var output aiTerminalOutput
		_ = json.Unmarshal(result.Data, &output)
		n = len(output.Text)
	}
	d.aiWrite.audit.log(d.store.Directory(), ipc.AIAuditEntry{At: at, Source: p.name, SourceID: p.id, Tool: tool, Target: target, Outcome: outcome, Bytes: n})
}

func aiInspectionPane(kind model.TabKind, host, directory string) (model.Pane, error) {
	if kind != model.FilesTab && kind != model.GitTab {
		return model.Pane{}, fmt.Errorf("invalid inspection pane kind")
	}
	if host == "" {
		resolved, err := sessionDirectory(directory)
		if err != nil {
			return model.Pane{}, err
		}
		directory = resolved
	} else if !strings.HasPrefix(directory, "/") {
		return model.Pane{}, fmt.Errorf("provide an absolute remote directory")
	}
	return model.Pane{ID: rand.Text(), ViewKind: kind, CurrentDir: directory, CurrentDirRemote: host != "", Command: model.Command{Kind: model.Shell}, Status: model.Exited}, nil
}
