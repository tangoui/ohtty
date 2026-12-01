package window

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

type pickerScope struct {
	Session, Directory, Host string
	Tab                      string
	NewSession               bool
}
type agentPicker struct {
	trusted              bool
	open, focus, loading bool
	scope                pickerScope
	query, problem       string
	choice, recent       model.AgentLaunchChoice
	selected             string
	showMissing          bool
	searchFocused        bool
	move                 int
	submit, alternate    bool
	items                []agent.Inventory
	inventoryError       string
	newlyInstalled       map[agent.ID]bool
	inventoryRequest     context.Context
	installPreviews      map[agent.ID]*pickerInstallPreview
}

type pickerInstallPreview struct {
	plan    *agent.ToolPlan
	problem string
}

func (w *Window) agentToolsSupported() bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.AgentToolsV1 != 0
}
func (w *Window) lastAgentChoice(host string) model.AgentLaunchChoice {
	if choice := w.state.Settings.AgentChoices[host]; choice.AgentID != "" {
		return choice
	}
	return model.AgentLaunchChoice{AgentID: "shell", Surface: "terminal"}
}
func (w *Window) tabPickerScope() pickerScope {
	scope := pickerScope{Session: w.view.session, Directory: w.defaultDirectory(), Host: "local"}
	if s := w.state.Session(scope.Session); s != nil && s.HostID != "" {
		scope.Host = s.HostID
		if t := w.currentTab(s); t != nil && t.HostID != "" {
			scope.Host, scope.Tab = t.HostID, t.ID
			scope.Directory = t.Directory
			if pane := s.Pane(w.view.pane); pane != nil {
				scope.Directory = pane.CurrentDir
			}
		}
	}
	return scope
}
func (w *Window) openAgentPicker(scope pickerScope) {
	if !w.agentToolsSupported() || scope.Host != "local" && !w.remoteToolsAvailable() {
		if scope.NewSession {
			w.createSession(scope.Directory, model.Command{Kind: model.Shell})
		} else {
			w.createTab(model.Command{Kind: model.Shell})
		}
		return
	}
	recent := w.lastAgentChoice(scope.Host)
	w.agentPicker = agentPicker{open: true, focus: true, loading: true, scope: scope, choice: recent, recent: recent,
		selected: string(recent.AgentID), items: w.agentPickerInventory[scope.Host]}
	w.requestAgentPickerInventory(false)
}
func (w *Window) requestAgentPickerInventory(refresh bool) {
	remote := w.client
	p := &w.agentPicker
	scope := p.scope
	request := ipc.Control{Op: "agentInventory", AgentProbe: true}
	p.loading, p.problem, p.inventoryError, p.installPreviews = true, "", "", nil
	if remote == nil {
		p.loading, p.inventoryError = false, "后台服务已断开"
		return
	}
	if refresh {
		request.Name = "refresh-login-path"
	}
	if scope.Host != "local" {
		request.Op, request.SessionID, request.TabID = "remoteAgentInventory", scope.Session, scope.Tab
	}
	ctx, cancel := context.WithTimeout(w.ctx, 30*time.Second)
	p.inventoryRequest = ctx
	go func() {
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, request, &result)
		w.post(func() {
			if p.inventoryRequest != ctx {
				return
			}
			p.loading = false
			if w.client != remote {
				p.inventoryError = "后台连接已变化"
				return
			}
			if err != nil {
				p.inventoryError = err.Error()
				return
			}
			previous := make(map[agent.ID]bool, len(p.items))
			for _, item := range p.items {
				previous[item.Tool.ID] = item.Selected().Path != ""
			}
			p.newlyInstalled = make(map[agent.ID]bool)
			for _, item := range result.Agents {
				if item.Selected().Path != "" && !previous[item.Tool.ID] {
					p.newlyInstalled[item.Tool.ID] = true
				}
			}
			p.items = result.Agents
			if w.agentPickerInventory == nil {
				w.agentPickerInventory = make(map[string][]agent.Inventory)
			}
			w.agentPickerInventory[scope.Host] = result.Agents
		})
	}()
}

func (w *Window) pickerInstallPreview(p *agentPicker, id agent.ID) *pickerInstallPreview {
	if preview := p.installPreviews[id]; preview != nil {
		return preview
	}
	if p.installPreviews == nil {
		p.installPreviews = make(map[agent.ID]*pickerInstallPreview)
	}
	preview := new(pickerInstallPreview)
	p.installPreviews[id] = preview
	scope := p.scope
	request := ipc.Control{Op: "toolPreview", SessionID: scope.Session, Dir: scope.Directory,
		ToolRequest: agent.ToolRequest{AgentID: id, Action: "install"}}
	if scope.Host != "local" {
		request.Op, request.TabID = "remoteToolPreview", scope.Tab
	}
	remote := w.client
	if remote == nil {
		preview.problem = "后台服务已断开，请重新检测"
		return preview
	}
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 30*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, request, &result)
		w.post(func() {
			if w.client != remote || p.installPreviews[id] != preview {
				return
			}
			switch {
			case err != nil:
				preview.problem = err.Error()
			case result.ToolPlan == nil:
				preview.problem = "未能生成安装命令，请重新检测"
			default:
				preview.plan = result.ToolPlan
			}
		})
	}()
	return preview
}

func (w *Window) installToolFromPicker(p *agentPicker, id agent.ID) {
	preview := w.pickerInstallPreview(p, id)
	if preview.plan == nil || w.agentTools.pending {
		return
	}
	plan := preview.plan
	w.startAgentTool(*plan, nil, true, func(err error) {
		if p.installPreviews[id] == preview {
			preview.plan, preview.problem = nil, err.Error()
		}
	})
}
func pickerMatches(items []agent.Inventory, query string) []agent.Inventory {
	query = strings.ToLower(strings.TrimSpace(query))
	matches := make([]agent.Inventory, 0, len(items))
	for _, item := range items {
		if strings.Contains(strings.ToLower(item.Tool.Name+" "+string(item.Tool.ID)+" "+item.Tool.Program), query) {
			matches = append(matches, item)
		}
	}
	return matches
}
func (w *Window) repeatAgentChoice() {
	scope := w.tabPickerScope()
	if !w.agentToolsSupported() || scope.Host != "local" && !w.remoteToolsAvailable() {
		w.createTab(model.Command{Kind: model.Shell})
		return
	}
	choice := w.lastAgentChoice(scope.Host)
	if choice.Surface == "chat" && choice.AgentID == "claude" {
		w.openAgentPicker(scope)
		return
	}
	w.launchAgentChoice(scope, choice)
}
func (w *Window) launchAgentChoice(scope pickerScope, choice model.AgentLaunchChoice) {
	if scope.Host != "local" {
		w.agentPicker.open = false
		if choice.AgentID == "shell" {
			w.call(ipc.Control{Op: "createSSHTab", SessionID: scope.Session, Name: scope.Host, Dir: scope.Directory}, func(result ipc.Result) { w.activateTabLocally(result.TabID); w.setPane(result.PaneID) })
		} else {
			w.call(ipc.Control{Op: "remoteAgentTerminal", SessionID: scope.Session, TabID: scope.Tab, AgentName: choice.AgentID},
				func(result ipc.Result) { w.activateTabLocally(result.TabID); w.setPane(result.PaneID) })
		}
		return
	}
	if choice.Surface == "chat" {
		if !w.chatPickerCapable(choice.AgentID) || choice.AgentID == "claude" && !w.agentPicker.trusted {
			return
		}
		if filepath.IsAbs(scope.Directory) {
			sessionID := scope.Session
			if scope.NewSession {
				sessionID = ""
			}
			w.agentPicker.open = false
			w.call(ipc.Control{Op: "chatCreate", SessionID: sessionID, PaneID: w.recentTerminalPane(), Dir: scope.Directory,
				RememberAgent: true, Chat: ipc.ChatRequest{AgentID: choice.AgentID, Trusted: w.agentPicker.trusted, Model: choice.Model, Effort: choice.Effort}},
				func(result ipc.Result) {
					w.openDraftChat(result, "")
					if session := w.state.Session(result.SessionID); session != nil {
						if tab := session.Tab(result.TabID); tab != nil {
							view := w.chatView(tab.ConversationID)
							view.model, view.effort = choice.Model, choice.Effort
						}
					}
				})
		}
		return
	}
	kind := model.AgentTool
	if choice.AgentID == "shell" {
		kind = model.Shell
	}
	command := model.Command{Kind: kind}
	if kind == model.AgentTool {
		command.AgentName, command.Model, command.Effort = choice.AgentID, choice.Model, choice.Effort
	}
	req := ipc.Control{Op: "createTab", SessionID: scope.Session, PaneID: w.recentTerminalPane(), Command: command, RememberAgent: true}
	if scope.NewSession {
		if !filepath.IsAbs(strings.TrimSpace(scope.Directory)) {
			w.agentPicker.problem = "请输入工作目录的绝对路径"
			return
		}
		req.Op, req.Dir, req.SessionID, req.PaneID = "create", strings.TrimSpace(scope.Directory), "", ""
	}
	w.agentPicker.open = false
	w.call(req, func(result ipc.Result) {
		if scope.NewSession {
			w.showSession(result.SessionID)
		} else {
			w.activateTabLocally(result.TabID)
		}
		w.setPane(result.PaneID)
	})
}

func (w *Window) chatPickerCapable(id agent.ID) bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.ChatV1 != 0 && (id == "claude" || id == "codex")
}
