package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

func remoteAgentInventory(ctx context.Context, term *terminal, id agent.ID, versions bool) ([]agent.Inventory, map[string]agent.Instance, error) {
	if term == nil {
		return nil, nil, errors.New("请先连接此主机的 SSH 终端")
	}
	peer, err := dialRemoteTool(ctx, term)
	if err != nil {
		return nil, nil, err
	}
	defer peer.Close()
	if peer.Welcome.Capabilities&ipc.AgentToolsV1 == 0 {
		return nil, nil, errors.New("此 SSH 宿主版本较旧，请打开新的 SSH 标签页")
	}
	var result ipc.Result
	if err = peer.Call(ctx, ipc.Control{Op: "sshTool", Name: "agentInventory", AgentName: id, AgentProbe: versions}, &result); err != nil {
		return nil, nil, err
	}
	if result.RemoteOutput == nil {
		return nil, nil, ipc.ErrProtocol
	}
	catalog := agent.Catalog()
	if id != "" {
		item, known := agent.Lookup(id)
		if !known {
			return nil, nil, ipc.ErrProtocol
		}
		catalog = []agent.Descriptor{item}
	}
	inventory, instances := agent.ParseRemoteInventory(catalog, string(result.RemoteOutput.Data))
	return inventory, instances, nil
}

func (d *Daemon) remoteAgents(request ipc.Control) ipc.Result {
	term, host, _ := d.findRemoteHost(request)
	if host == "" {
		return fail(errors.New("请选择 SSH 主机的标签页"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 13*time.Second)
	defer cancel()
	inventory, _, err := remoteAgentInventory(ctx, term, request.AgentName, request.AgentProbe)
	if err != nil {
		return fail(err)
	}
	if request.AgentUpdates {
		web := &http.Client{Timeout: 1500 * time.Millisecond}
		for i := range inventory {
			inventory[i].Update = agent.LatestVersion(ctx, web, inventory[i].Selected())
		}
	}
	return ipc.Result{Agents: inventory}
}

func scanRemoteInventory(ctx context.Context, term *terminal, force bool, prior inventoryData) (inventoryData, error) {
	if term == nil {
		return inventoryData{}, errors.New("请先连接此主机的 SSH 终端")
	}
	ctx, cancel := context.WithTimeout(ctx, 13*time.Second)
	defer cancel()
	peer, err := dialRemoteTool(ctx, term)
	if err != nil {
		return inventoryData{}, err
	}
	defer peer.Close()
	if peer.Welcome.Capabilities&ipc.AgentToolsV1 == 0 {
		return inventoryData{}, errors.New("此 SSH 宿主版本较旧，请打开新的 SSH 标签页")
	}
	request := ipc.Control{Op: "sshTool", Name: "agentInventory", AgentProbe: true}
	if peer.Welcome.Capabilities&ipc.AgentInventoryV1 != 0 {
		scan := prior.Scan
		if force {
			scan.LoginPath, scan.LoginPathAt = "", time.Time{}
		}
		request.AgentInventory = &scan
	}
	var result ipc.Result
	if err := peer.Call(ctx, request, &result); err != nil {
		return inventoryData{}, err
	}
	if result.InventoryScan != nil {
		return inventoryData{Agents: result.Agents, Scan: *result.InventoryScan}, nil
	}
	if result.RemoteOutput == nil {
		return inventoryData{}, ipc.ErrProtocol
	}
	items, _ := agent.ParseRemoteInventory(agent.Catalog(), string(result.RemoteOutput.Data))
	return inventoryData{Agents: items}, nil
}

func (d *Daemon) remoteAgentTerminal(request ipc.Control) ipc.Result {
	term, host, directory := d.findRemoteHost(request)
	if host == "" || request.AgentName == "" {
		return fail(ipc.ErrProtocol)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 13*time.Second)
	defer cancel()
	items, _, err := remoteAgentInventory(ctx, term, request.AgentName, false)
	if err != nil {
		return fail(err)
	}
	if len(items) != 1 || items[0].Selected().Path == "" {
		return fail(errors.New("SSH 主机未检测到该 Agent"))
	}
	workdir := directory
	if !path.IsAbs(workdir) {
		workdir = "/"
	}
	spec, err := agent.TerminalLaunch(items[0].Selected(), agent.LaunchOptions{Directory: workdir})
	if err != nil {
		return fail(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	session := next.Session(request.SessionID)
	if session == nil || d.terminals[term.paneID] != term {
		return fail(errors.New("SSH 连接已变化"))
	}
	pane, process, err := d.launchSSH(next, session.ID, host, directory, "", false, request.TerminalPalette, spec.Args...)
	if err != nil {
		return fail(err)
	}
	pane.Agent = model.CommandKind(request.AgentName)
	tab := model.Tab{ID: rand.Text(), Name: items[0].Tool.Name, Kind: model.SSHTab, HostID: host, Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}}
	session.Tabs = append(session.Tabs, tab)
	session.SelectTab(tab.ID)
	if next.Settings.AgentChoices == nil {
		next.Settings.AgentChoices = make(map[string]model.AgentLaunchChoice)
	}
	next.Settings.AgentChoices[host] = model.AgentLaunchChoice{AgentID: request.AgentName, Surface: "terminal"}
	if err = d.save(next); err != nil {
		process.retire()
		return fail(err)
	}
	d.trackTerminal(process)
	return ipc.Result{SessionID: session.ID, TabID: tab.ID, PaneID: pane.ID, State: new(d.state.Clone())}
}

func planRemoteTool(request agent.ToolRequest, inventory []agent.Inventory, instances map[string]agent.Instance, host string) (agent.ToolPlan, error) {
	if len(inventory) != 1 {
		return agent.ToolPlan{}, ipc.ErrProtocol
	}
	selected := inventory[0].Selected()
	if request.Path != "" && request.Path != selected.Path {
		return agent.ToolPlan{}, errors.New("远端 CLI 路径已变化")
	}
	plan, err := agent.PlanToolOperation(request, selected, func(name string) string { return instances["manager:"+name].Path })
	if err != nil {
		return plan, err
	}
	if plan.Source == "npm" && request.Action != "install" {
		root := instances["manager:npmroot"].Path
		if root == "" || !strings.HasPrefix(selected.RealPath, strings.TrimSuffix(root, "/")+"/") {
			return agent.ToolPlan{}, errors.New("远端 npm 目录与当前 CLI 的来源不一致")
		}
	}
	var manager agent.Instance
	for key, item := range instances {
		if strings.HasPrefix(key, "manager:") && item.Path == plan.Executable {
			manager = item
			break
		}
	}
	plan.HostID = host
	plan.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%s", host, plan.Fingerprint, manager.Fingerprint, plan.Preview())))
	return plan, nil
}

func (d *Daemon) previewRemoteTool(request ipc.Control) ipc.Result {
	term, host, directory := d.findRemoteHost(request)
	if host == "" {
		return fail(errors.New("请选择 SSH 主机的标签页"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 13*time.Second)
	defer cancel()
	inventory, instances, err := remoteAgentInventory(ctx, term, request.ToolRequest.AgentID, false)
	if err != nil {
		return fail(err)
	}
	plan, err := planRemoteTool(request.ToolRequest, inventory, instances, host)
	if err != nil {
		return fail(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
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
	plan.ID = rand.Text()
	d.toolPreviews[plan.ID] = toolPreview{plan: plan, session: request.SessionID, directory: directory, tab: request.TabID, expires: now.Add(5 * time.Minute)}
	return ipc.Result{ToolPlan: &plan}
}

func (d *Daemon) startRemoteTool(request ipc.Control, preview toolPreview) ipc.Result {
	if len(request.ToolCleanup) > 0 {
		return fail(ipc.ErrProtocol)
	}
	scope := ipc.Control{SessionID: preview.session, TabID: preview.tab}
	term, host, _ := d.findRemoteHost(scope)
	if host != preview.plan.HostID {
		return fail(errors.New("目标 SSH 主机已变化"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 13*time.Second)
	defer cancel()
	inventory, instances, err := remoteAgentInventory(ctx, term, preview.plan.Request.AgentID, false)
	if err != nil {
		return fail(err)
	}
	plan, err := planRemoteTool(preview.plan.Request, inventory, instances, host)
	if err != nil {
		return fail(err)
	}
	if plan.Fingerprint != preview.plan.Fingerprint || !slices.Equal(plan.Args, preview.plan.Args) {
		return fail(errors.New("远端工具或包管理器已更改，请重新确认"))
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if existing, ok := d.existingToolLocked(preview.plan.ID); ok {
		return existing
	}
	if _, ok := d.toolPreviews[preview.plan.ID]; !ok {
		return fail(errors.New("操作已处理"))
	}
	if d.terminals[term.paneID] != term {
		return fail(errors.New("SSH 连接已变化，请重新确认"))
	}
	next := d.state.Clone()
	session := next.Session(preview.session)
	if session == nil {
		return fail(errors.New("会话已关闭"))
	}
	if result, busy := d.toolInstallerBusyLocked(plan); busy {
		return result
	}
	directory := preview.directory
	if !path.IsAbs(directory) {
		directory = ""
	}
	command := model.Command{Kind: model.ToolOperation, Text: plan.Title, AgentName: plan.Request.AgentID, OperationID: preview.plan.ID, Installer: plan.InstallerGroup()}
	pane := model.Pane{ID: rand.Text(), Command: command, CurrentDir: directory, CurrentDirRemote: true, Status: model.Running, LastCommand: plan.Title}
	tab := model.Tab{ID: rand.Text(), Name: plan.Title, Kind: model.SSHTab, HostID: host, Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}}
	session.Tabs = append(session.Tabs, tab)
	session.SelectTab(tab.ID)
	if err := d.save(next); err != nil {
		return fail(err)
	}
	delete(d.toolPreviews, preview.plan.ID)
	_, process, err := d.launchSSH(next, session.ID, host, directory, pane.ID, false, nil, append([]string{plan.Executable}, plan.Args...)...)
	if err != nil {
		failed := d.state.Clone()
		failed.Session(session.ID).Pane(pane.ID).Status = model.Interrupted
		return fail(errors.Join(err, d.save(failed)))
	}
	d.trackTerminal(process)
	return ipc.Result{SessionID: session.ID, TabID: tab.ID, PaneID: pane.ID, State: new(d.state.Clone())}
}
