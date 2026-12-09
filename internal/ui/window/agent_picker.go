package window

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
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
	chooseSSHHost        bool
	searchFocused        bool
	move                 int
	submit, alternate    bool
	items                []agent.Inventory
	inventoryError       string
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
	if s := w.state.Session(scope.Session); s != nil {
		if s.HostID != "" {
			scope.Host = s.HostID
		}
		if t := w.currentTab(s); t != nil && t.HostID != "" {
			scope.Host, scope.Tab = t.HostID, t.ID
			scope.Directory = t.Directory
			if pane := s.Pane(w.view.pane); pane != nil && pane.CurrentDirRemote {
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
	cached := w.agentPickerInventory[scope.Host]
	w.agentPicker = agentPicker{open: true, focus: true, loading: true, scope: scope, choice: recent, recent: recent,
		selected: string(recent.AgentID), items: cached.Agents}
	w.requestAgentPickerInventory(false)
}
func (w *Window) requestAgentPickerInventory(refresh bool) {
	remote := w.client
	p := &w.agentPicker
	scope := p.scope
	request := ipc.Control{Op: "agentInventory", AgentProbe: true}
	p.loading = refresh || len(p.items) == 0 || w.agentPickerInventory[scope.Host].Refreshing
	p.problem, p.inventoryError, p.installPreviews = "", "", nil
	if remote == nil {
		p.loading, p.inventoryError = false, localizedChatProblem("picker.backendDisconnected")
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
				p.inventoryError = localizedChatProblem("picker.connectionChanged")
				return
			}
			if err != nil {
				p.inventoryError = err.Error()
				return
			}
			status := ipc.AgentInventoryStatus{Host: scope.Host}
			if result.Inventory != nil {
				status = *result.Inventory
			}
			w.updateAgentInventory(ipc.AgentInventoryUpdate{AgentInventoryStatus: status, Agents: result.Agents})
		})
	}()
}

func (w *Window) updateAgentInventory(update ipc.AgentInventoryUpdate) {
	if cached := w.agentPickerInventory[update.Host]; cached.Revision > update.Revision {
		update = cached
	}
	if w.agentPickerInventory == nil {
		w.agentPickerInventory = make(map[string]ipc.AgentInventoryUpdate)
	}
	w.agentPickerInventory[update.Host] = update
	if p := &w.agentPicker; p.scope.Host == update.Host {
		p.items, p.loading, p.inventoryError = update.Agents, update.Refreshing, update.Problem
	}
	if view := &w.agentTools; view.inventoryHost() == update.Host && update.Revision != 0 {
		view.rows, view.refreshing = update.Agents, update.Refreshing
		if update.Problem != "" {
			view.status = update.Problem
		} else if update.UpdatesChecked && !update.Refreshing {
			view.lastUpdateCheck = update.At
		}
	}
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
		preview.problem = localizedChatProblem("picker.recheckAfterDisconnect")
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
				preview.problem = localizedChatProblem("picker.installPlanFailed")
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
func newTabActionHelp(action model.NewTabAction) string {
	switch action {
	case model.NewTabPicker:
		return i18n.Text("picker.newTabPick")
	case model.NewTabRepeat:
		return i18n.Text("picker.newTabRepeat")
	default:
		return i18n.Text("picker.newTabDefaultShell")
	}
}

func (w *Window) newTabTooltip() string {
	switch w.state.Settings.NewTabBehavior() {
	case model.NewTabPicker:
		return i18n.Text("picker.openLauncherShortcut")
	case model.NewTabRepeat:
		id := w.lastAgentChoice(w.tabPickerScope().Host).AgentID
		name := "Shell"
		if tool, ok := agent.Lookup(id); ok {
			name = tool.Name
		} else if id != "shell" {
			name = string(id)
		}
		return i18n.Text("picker.lastChoiceShortcut", "name", name)
	default:
		return i18n.Text("picker.newTerminalShortcut")
	}
}

func (w *Window) openNewTab() {
	if w.client == nil || w.busy {
		return
	}
	scope := w.tabPickerScope()
	switch w.state.Settings.NewTabBehavior() {
	case model.NewTabPicker:
		if w.agentToolsSupported() {
			w.openAgentPicker(scope)
			return
		}
	case model.NewTabRepeat:
		w.repeatAgentChoice(scope)
		return
	}
	w.openDefaultShellTab(scope)
}

func (w *Window) openDefaultShellTab(scope pickerScope) {
	if scope.Host != "local" {
		w.openSSHShellTab(scope)
		return
	}
	shell := model.Command{Kind: model.Shell}
	if scope.Session == "" {
		w.createSession(scope.Directory, shell)
		return
	}
	directory := ""
	if tab := w.currentTab(w.state.Session(scope.Session)); tab != nil && !tab.IsTerminal() {
		directory = tab.Directory
		if tab.Kind == model.ChatTab {
			directory = w.state.Conversations[tab.ConversationID].CWD
		}
		if !filepath.IsAbs(directory) {
			directory = ""
		}
	}
	w.createTabAt(shell, directory)
}

func (w *Window) openSSHShellTab(scope pickerScope) {
	w.call(ipc.Control{Op: "createSSHTab", SessionID: scope.Session, Name: scope.Host, Dir: scope.Directory}, func(result ipc.Result) {
		w.activateTabLocally(result.TabID)
		w.setPane(result.PaneID)
	})
}

func (w *Window) repeatAgentChoice(scope pickerScope) {
	if !w.agentToolsSupported() || scope.Host != "local" && !w.remoteToolsAvailable() {
		w.createTab(model.Command{Kind: model.Shell})
		return
	}
	choice := w.lastAgentChoice(scope.Host)
	if choice.Surface == "chat" && agent.ChatNeedsTrust(choice.AgentID) {
		w.openAgentPicker(scope)
		return
	}
	w.launchAgentChoice(scope, choice)
}
func (w *Window) launchAgentChoice(scope pickerScope, choice model.AgentLaunchChoice) {
	if scope.Host != "local" {
		w.agentPicker.open = false
		if choice.AgentID == "shell" {
			w.openSSHShellTab(scope)
		} else {
			w.call(ipc.Control{Op: "remoteAgentTerminal", SessionID: scope.Session, TabID: scope.Tab, AgentName: choice.AgentID},
				func(result ipc.Result) { w.activateTabLocally(result.TabID); w.setPane(result.PaneID) })
		}
		return
	}
	if choice.Surface == "chat" {
		if !w.chatPickerCapable(choice.AgentID) || agent.ChatNeedsTrust(choice.AgentID) && !w.agentPicker.trusted {
			return
		}
		if filepath.IsAbs(scope.Directory) {
			sessionID := scope.Session
			if scope.NewSession {
				sessionID = ""
			}
			w.agentPicker.open = false
			w.call(ipc.Control{Op: "chatCreate", SessionID: sessionID, PaneID: w.recentTerminalPane(), Dir: scope.Directory,
				RememberAgent: true, Chat: ipc.ChatRequest{AgentID: choice.AgentID, Trusted: w.agentPicker.trusted}},
				func(result ipc.Result) {
					w.openDraftChat(result, "")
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
			w.agentPicker.problem = localizedChatProblem("picker.absolutePathRequired")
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
	return w.client != nil && w.client.Welcome.Capabilities&ipc.ChatV1 != 0 && agent.SessionSupportFor(id).Chat
}
