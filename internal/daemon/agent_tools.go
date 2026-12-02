package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/childproc"
	"github.com/tangoui/ohtty/internal/envscrub"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/pty"
)

type toolPreview struct {
	plan               agent.ToolPlan
	session, directory string
	tab, retryPane     string
	expires            time.Time
}

func (d *Daemon) setAgentDefault(request ipc.Control) ipc.Result {
	if _, ok := agent.Lookup(request.AgentName); !ok {
		return fail(ipc.ErrProtocol)
	}
	host := "local"
	d.mu.Lock()
	defer d.mu.Unlock()
	if request.TabID != "" {
		session := d.state.Session(request.SessionID)
		if session == nil {
			return fail(errors.New("会话已关闭"))
		}
		tab := session.Tab(request.TabID)
		if tab == nil || tab.Kind != model.SSHTab || tab.HostID == "" {
			return fail(errors.New("请选择 SSH 主机的终端标签页"))
		}
		host = tab.HostID
	}
	next := d.state.Clone()
	if next.Settings.AgentChoices == nil {
		next.Settings.AgentChoices = make(map[string]model.AgentLaunchChoice)
	}
	if next.Settings.AgentChoices[host].AgentID != request.AgentName {
		next.Settings.AgentChoices[host] = model.AgentLaunchChoice{AgentID: request.AgentName, Surface: "terminal"}
		if err := d.save(next); err != nil {
			return fail(err)
		}
	}
	return ipc.Result{State: new(d.state.Clone())}
}

func (d *Daemon) previewTool(request ipc.Control) ipc.Result {
	return d.previewLocalTool(request, "")
}

func (d *Daemon) previewToolRetry(request ipc.Control, remoteAllowed bool) ipc.Result {
	d.mu.Lock()
	session := d.state.Session(request.SessionID)
	pane, tab := retryToolTarget(session, request.TabID, request.PaneID)
	if pane == nil {
		d.mu.Unlock()
		return fail(errors.New("原工具操作已变化，请重新选择"))
	}
	request.ToolRequest = pane.Command.ToolOperationRequest()
	request.Dir = pane.CurrentDir
	remote := tab.Kind == model.SSHTab
	d.mu.Unlock()
	if remote {
		if !remoteAllowed {
			return fail(ipc.ErrProtocol)
		}
		return d.previewRemoteTool(request, request.PaneID)
	}
	return d.previewLocalTool(request, request.PaneID)
}

func retryToolTarget(session *model.Session, tabID, paneID string) (*model.Pane, *model.Tab) {
	tab := session.Tab(tabID)
	if tab == nil || session.TabForPane(paneID) != tab {
		return nil, nil
	}
	pane := session.Pane(paneID)
	if !pane.CanRerunToolOperation() {
		return nil, nil
	}
	return pane, tab
}

func (d *Daemon) previewLocalTool(request ipc.Control, retryPane string) ipc.Result {
	plan, err := d.planLocalTool(request.ToolRequest)
	if err != nil {
		return fail(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	directory := request.Dir
	if session := d.state.Session(request.SessionID); session != nil {
		if session.HostID != "local" {
			return fail(errors.New("此版本仅支持本机工具管理"))
		}
		if retryPane == "" || directory == "" {
			directory = session.Dir
		}
	} else if request.SessionID != "" {
		return fail(errors.New("会话已关闭"))
	}
	if directory == "" {
		directory, _ = os.UserHomeDir()
	}
	if _, err := sessionDirectory(directory); err != nil {
		return fail(err)
	}
	return d.rememberToolPreview(toolPreview{plan: plan, session: request.SessionID, directory: directory, tab: request.TabID, retryPane: retryPane})
}

// rememberToolPreview runs with d.mu held.
func (d *Daemon) rememberToolPreview(preview toolPreview) ipc.Result {
	if preview.retryPane != "" {
		if pane, _ := retryToolTarget(d.state.Session(preview.session), preview.tab, preview.retryPane); pane == nil {
			return fail(errors.New("原工具操作已变化，请重新选择"))
		}
	}
	now := time.Now()
	if d.toolPreviews == nil {
		d.toolPreviews = make(map[string]toolPreview)
	}
	for id, entry := range d.toolPreviews {
		if now.After(entry.expires) {
			delete(d.toolPreviews, id)
		}
	}
	if len(d.toolPreviews) >= 128 {
		return fail(errors.New("确认请求过多，请稍后再试"))
	}
	preview.plan.ID = rand.Text()
	preview.expires = now.Add(5 * time.Minute)
	d.toolPreviews[preview.plan.ID] = preview
	return ipc.Result{ToolPlan: &preview.plan}
}

func buildToolPlan(request agent.ToolRequest) (agent.ToolPlan, error) {
	host := agentHost()
	shell, _ := pty.DefaultShell()
	if runtime.GOOS != "windows" {
		var err error
		host.LoginPath, err = loginPath(shell, false)
		if err != nil {
			return agent.ToolPlan{}, err
		}
	}
	inventory, err := agent.Probe(context.Background(), host, request.AgentID)
	if err != nil {
		return agent.ToolPlan{}, err
	}
	instance := inventory.Selected()
	if request.Path != "" {
		switch request.Path {
		case inventory.GUI.Path:
			instance = inventory.GUI
		case inventory.Login.Path:
			instance = inventory.Login
		default:
			return agent.ToolPlan{}, errors.New("CLI 路径已变化，请重新检测")
		}
	}
	path := instance.SearchPath
	if path == "" {
		path = host.GUIPath + string(os.PathListSeparator) + host.LoginPath
	}
	resolve := func(program string) string {
		for _, dir := range filepath.SplitList(path) {
			if filepath.IsAbs(dir) {
				if candidate, e := exec.LookPath(filepath.Join(dir, program)); e == nil {
					return candidate
				}
			}
		}
		return ""
	}
	plan, err := agent.PlanToolOperation(request, instance, resolve)
	if err != nil {
		return plan, err
	}
	info, err := os.Stat(plan.Executable)
	if err != nil {
		return agent.ToolPlan{}, err
	}
	if plan.Source == "npm" && request.Action != "install" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cmd := childproc.Background(exec.CommandContext(ctx, plan.Executable, "root", "--global"))
		cmd.Env = append(envscrub.Environ(), "PATH="+path)
		cmd.WaitDelay = 250 * time.Millisecond
		output, err := cmd.Output()
		root, resolveErr := filepath.EvalSymlinks(strings.TrimSpace(string(output)))
		relative, relativeErr := filepath.Rel(root, instance.RealPath)
		if err != nil || resolveErr != nil || relativeErr != nil || !filepath.IsLocal(relative) || relative == "." {
			return agent.ToolPlan{}, errors.New("当前 npm 实例不拥有检测到的 CLI")
		}
	}
	plan.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%v\x00%d\x00%d", plan.Fingerprint, plan.Preview(), info.Mode(), info.Size(), info.ModTime().UnixNano())))
	plan.SearchPath = path
	if request.Action == "uninstall" && ((request.AgentID == "codex" && os.Getenv("CODEX_HOME") == "") ||
		(request.AgentID == "claude" && os.Getenv("CLAUDE_CONFIG_DIR") == "")) {
		if home, err := os.UserHomeDir(); err == nil {
			plan.Data = agent.ToolDataPaths(request.AgentID, home)
		}
	}
	return plan, nil
}

func (d *Daemon) existingToolLocked(id string) (ipc.Result, bool) {
	for _, session := range d.state.Sessions {
		for _, tab := range session.Tabs {
			for _, pane := range tab.Panes {
				if pane.Command.Kind == model.ToolOperation && pane.Command.OperationID == id {
					result := ipc.Result{SessionID: session.ID, TabID: tab.ID, PaneID: pane.ID, State: new(d.state.Clone())}
					return result, true
				}
			}
		}
	}
	return ipc.Result{}, false
}

func (d *Daemon) toolInstallerBusyLocked(plan agent.ToolPlan, retry bool) (ipc.Result, bool) {
	busy := false
	for _, session := range d.state.Sessions {
		for _, tab := range session.Tabs {
			if tab.HostID != plan.HostID {
				continue
			}
			for _, pane := range tab.Panes {
				if pane.Status != model.Running || pane.Command.Kind != model.ToolOperation {
					continue
				}
				if pane.Command.AgentName == plan.Request.AgentID {
					if retry {
						return fail(errors.New("此工具已有操作正在运行，请稍后重试")), true
					}
					return ipc.Result{SessionID: session.ID, TabID: tab.ID, PaneID: pane.ID, State: new(d.state.Clone())}, true
				}
				busy = busy || pane.Command.Installer == "" || pane.Command.Installer == plan.InstallerGroup()
			}
		}
	}
	if busy && retry {
		return fail(errors.New("包管理器忙，请稍后重试")), true
	}
	return ipc.Result{ToolQueued: busy, State: new(d.state.Clone())}, busy
}

func (d *Daemon) startTool(request ipc.Control) ipc.Result {
	id := request.ToolPlanID
	if id == "" {
		return fail(ipc.ErrProtocol)
	}
	d.mu.Lock()
	if existing, ok := d.existingToolLocked(id); ok {
		d.mu.Unlock()
		return existing
	}
	preview, ok := d.toolPreviews[id]
	d.mu.Unlock()
	if !ok || time.Now().After(preview.expires) || request.ToolFingerprint == "" || request.ToolFingerprint != preview.plan.Fingerprint {
		return fail(errors.New("操作预览已失效，请重新确认"))
	}
	if preview.plan.HostID != "" {
		return d.startRemoteTool(request, preview)
	}
	plan, err := d.planLocalTool(preview.plan.Request)
	if err != nil {
		return fail(err)
	}
	if plan.Fingerprint != preview.plan.Fingerprint || !slices.Equal(plan.Args, preview.plan.Args) {
		return fail(errors.New("CLI 或包管理器已更改，请重新确认"))
	}
	for _, key := range request.ToolCleanup {
		match := func(data agent.ToolDataPath) bool { return data.Key == key && slices.Contains(preview.plan.Data, data) }
		if !slices.ContainsFunc(plan.Data, match) {
			return fail(errors.New("所选用户数据已变化，请重新确认"))
		}
	}
	if len(request.ToolCleanup) > len(plan.Data) {
		return fail(ipc.ErrProtocol)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if existing, ok := d.existingToolLocked(id); ok {
		return existing
	}
	if _, ok := d.toolPreviews[id]; !ok {
		return fail(errors.New("操作已处理"))
	}
	select {
	case <-d.stopping:
		return fail(errors.New("后台服务正在退出"))
	default:
	}
	if result, busy := d.toolInstallerBusyLocked(plan, preview.retryPane != ""); busy {
		return result
	}
	next := d.state.Clone()
	session := next.Session(preview.session)
	if session == nil {
		if preview.session != "" {
			return fail(errors.New("会话已关闭"))
		}
		next.Sessions = append(next.Sessions, model.Session{ID: rand.Text(), Name: "AI 工具", NameMode: "manual", HostID: "local", Dir: preview.directory})
		session = &next.Sessions[len(next.Sessions)-1]
		next.AssignProjectGroup(session)
	}
	directory, err := sessionDirectory(preview.directory)
	if err != nil {
		return fail(err)
	}
	command := model.Command{Kind: model.ToolOperation, Text: plan.Title, AgentName: plan.Request.AgentID, OperationID: id, Installer: plan.InstallerGroup(), ToolRequest: plan.Request}
	options := pty.Options{Path: plan.Executable, Args: append([]string{plan.Executable}, plan.Args...), Dir: directory, Cols: 80, Rows: 24}
	options.Env = append(envscrub.Environ(), "PATH="+plan.SearchPath)
	if len(request.ToolCleanup) > 0 {
		executable, err := os.Executable()
		if err != nil {
			return fail(err)
		}
		options.Args = append([]string{executable, "ai-tool-uninstall", string(plan.Request.AgentID), strings.Join(request.ToolCleanup, ",")}, options.Args...)
		options.Path = executable
	}
	pane := model.Pane{ID: rand.Text(), Command: command, Status: model.Running, CurrentDir: directory, LastCommand: plan.Title}
	tabID, err := d.saveToolStart(next, session, preview, pane, model.TerminalTab)
	if err != nil {
		return fail(err)
	}
	_, term, err := d.startPreparedPane(session.ID, command, pane.ID, "", session.Name, false, "", options, plan.Title, nil)
	if err != nil {
		state := d.state.Clone()
		failed := state.Session(session.ID).Pane(pane.ID)
		failed.Status, failed.InterruptedAt = model.Interrupted, time.Now()
		return fail(errors.Join(err, d.save(state)))
	}
	d.trackTerminal(term)
	return ipc.Result{SessionID: session.ID, TabID: tabID, PaneID: pane.ID, State: new(d.state.Clone())}
}

// saveToolStart runs with d.mu held and consumes the confirmation only after saving.
func (d *Daemon) saveToolStart(next model.State, session *model.Session, preview toolPreview, pane model.Pane, kind model.TabKind) (string, error) {
	var tabID string
	if preview.retryPane == "" {
		tabID = rand.Text()
		tab := model.Tab{ID: tabID, Name: pane.Command.Text, Kind: kind, HostID: preview.plan.HostID,
			Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}}
		session.Tabs = append(session.Tabs, tab)
	} else {
		previous, tab := retryToolTarget(session, preview.tab, preview.retryPane)
		if previous == nil || tab.Kind != kind || tab.HostID != preview.plan.HostID {
			return "", errors.New("原工具操作已变化，请重新预览")
		}
		tabID = tab.ID
		pane.Name = previous.Name
		session.ReplacePane(previous.ID, pane)
		if next.Attention.Forget(preview.retryPane) {
			next.Attention.Revision++
		}
	}
	session.SelectTab(tabID)
	if err := d.save(next); err != nil {
		return "", err
	}
	delete(d.toolPreviews, preview.plan.ID)
	if preview.retryPane != "" {
		if old := d.terminals[preview.retryPane]; old != nil {
			d.dropPaneFocus(preview.retryPane)
			delete(d.terminals, preview.retryPane)
			old.retire()
		}
		d.removeTerminalFiles(preview.retryPane)
	}
	return tabID, nil
}

func (d *Daemon) selectToolPath(request agent.ToolRequest) ipc.Result {
	host := agentHost()
	shell, _ := pty.DefaultShell()
	if runtime.GOOS != "windows" {
		var err error
		host.LoginPath, err = loginPath(shell, false)
		if err != nil {
			return fail(err)
		}
	}
	inventory, err := agent.Probe(context.Background(), host, request.AgentID)
	if err != nil {
		return fail(err)
	}
	if request.Path != "" && request.Path != inventory.GUI.Path && request.Path != inventory.Login.Path {
		return fail(errors.New("请选择检测到的 CLI 路径"))
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	if next.Settings.AgentPaths == nil {
		next.Settings.AgentPaths = make(map[agent.ID]string)
	}
	if request.Path == "" {
		delete(next.Settings.AgentPaths, request.AgentID)
	} else {
		next.Settings.AgentPaths[request.AgentID] = request.Path
	}
	if err := d.save(next); err != nil {
		return fail(err)
	}
	d.requestInventory("local", inventoryJob{again: true})
	return ipc.Result{State: new(d.state.Clone())}
}
