package window

import (
	"context"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

type agentToolsView struct {
	remoteSession, remoteTab, remoteHost string
	cleanup                              map[string]*bool
	cleanupConfirmed                     bool
	rows                                 []agent.Inventory
	query, status, filter                string
	pending, confirm, diagnose           bool
	retryPreview                         bool
	plan                                 agent.ToolPlan
	finding                              agent.Inventory
	operations                           map[string]trackedAgentTool
	queued                               []queuedAgentTool
	returnPicker                         *agentPicker
	refresh                              []trackedAgentTool
	refreshing                           bool
	requestedAt, lastUpdateCheck         time.Time
}

type queuedAgentTool struct {
	plan    agent.ToolPlan
	cleanup []string
	picker  *agentPicker
}

type trackedAgentTool struct {
	session, tab, pane, host string
	agent                    agent.ID
	picker                   *agentPicker
}

func (w *Window) agentToolsCall(request ipc.Control, done func(ipc.Result)) {
	w.runAgentToolsCall(request, done, nil)
}

func (w *Window) runAgentToolsCall(request ipc.Control, done func(ipc.Result), failed func(error)) {
	view := &w.agentTools
	if view.pending || !w.agentToolsSupported() {
		return
	}
	view.pending = true
	view.status = ""
	remote := w.client
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 33*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, request, &result)
		w.post(func() {
			if w.client != remote {
				view.pending = false
				return
			}
			defer w.checkToolOperation()
			if err != nil {
				view.pending = false
				if failed != nil {
					failed(err)
				} else {
					view.status = err.Error()
				}
				return
			}
			if result.State != nil {
				w.update(*result.State)
			}
			view.pending = false
			done(result)
		})
	}()
}
func (w *Window) refreshAgentTools(updates bool) {
	w.detectAgentTools("", updates, false)
}

func (w *Window) detectAgentTools(id agent.ID, updates, refresh bool) {
	view := &w.agentTools
	if view.pending || !w.agentToolsSupported() {
		return
	}
	request := ipc.Control{Op: "agentInventory", AgentProbe: true, AgentUpdates: updates, AgentName: id}
	if w.client.Welcome.Capabilities&ipc.AgentInventoryV1 != 0 {
		request.AgentName = ""
		view.requestedAt = time.Now()
	}
	if refresh {
		request.Name = "refresh-login-path"
	}
	if view.remoteHost != "" {
		request.Op, request.SessionID, request.TabID = "remoteAgentInventory", view.remoteSession, view.remoteTab
	}
	w.agentToolsCall(request, func(r ipc.Result) {
		if r.Inventory != nil {
			w.updateAgentInventory(ipc.AgentInventoryUpdate{AgentInventoryStatus: *r.Inventory, Agents: r.Agents})
			return
		}
		if id == "" || view.rows == nil {
			view.rows = r.Agents
		} else if len(r.Agents) == 1 {
			if index := slices.IndexFunc(view.rows, func(row agent.Inventory) bool { return row.Tool.ID == id }); index >= 0 {
				view.rows[index] = r.Agents[0]
			}
		}
		if updates {
			view.lastUpdateCheck = time.Now()
		}
	})
}

func (view *agentToolsView) inventoryHost() string {
	if view.remoteHost != "" {
		return view.remoteHost
	}
	return "local"
}

func (w *Window) returnToAgentPicker(previous *agentPicker) {
	for id, operation := range w.agentTools.operations {
		if operation.picker == previous {
			operation.picker = nil
			w.agentTools.operations[id] = operation
			break
		}
	}
	w.closeSettings()
	w.agentPicker = *previous
	p := &w.agentPicker
	p.open, p.focus = true, true
	w.requestAgentPickerInventory(w.client != nil && w.client.Welcome.Capabilities&ipc.AgentInventoryV1 == 0)
}
func (w *Window) previewAgentTool(item agent.Inventory, action string) {
	if running := w.runningAgentTools(w.agentTools.remoteHost)[item.Tool.ID]; running.pane != "" {
		w.showAgentToolOperation(running)
		return
	}
	w.requestAgentToolPlan(item, action, func(plan agent.ToolPlan) {
		w.confirmAgentTool(plan, false)
	})
}

func (w *Window) confirmAgentTool(plan agent.ToolPlan, retry bool) {
	view := &w.agentTools
	view.plan, view.confirm, view.retryPreview = plan, true, retry
	view.cleanup = make(map[string]*bool)
	view.cleanupConfirmed = false
	for _, item := range plan.Data {
		view.cleanup[item.Key] = new(bool)
	}
}

func (w *Window) previewAgentToolRetry(session, tab, pane string) {
	request := ipc.Control{Op: "toolRetryPreview", SessionID: session, TabID: tab, PaneID: pane}
	w.runAgentToolsCall(request, func(result ipc.Result) {
		if result.ToolPlan == nil {
			w.reportProblem(i18n.Text("agentTools.previewFailed"))
			return
		}
		w.confirmAgentTool(*result.ToolPlan, true)
	}, func(err error) { w.reportProblem(err.Error()) })
}

func (w *Window) requestAgentToolPlan(item agent.Inventory, action string, done func(agent.ToolPlan)) {
	request := agent.ToolRequest{AgentID: item.Tool.ID, Action: action, Path: item.Selected().Path}
	call := ipc.Control{Op: "toolPreview", SessionID: w.view.session, Dir: w.defaultDirectory(), ToolRequest: request}
	if view := w.agentTools; view.remoteHost != "" {
		call.Op, call.SessionID, call.TabID = "remoteToolPreview", view.remoteSession, view.remoteTab
	} else if session := w.state.Session(call.SessionID); session != nil && session.HostID != "local" {
		call.SessionID, call.Dir = "", w.home
	}
	w.agentToolsCall(call, func(result ipc.Result) {
		if result.ToolPlan != nil {
			done(*result.ToolPlan)
		}
	})
}
func (w *Window) renderAgentToolDialogs(c *ui.Context) {
	view := &w.agentTools
	if view.confirm {
		plan := view.plan
		var cleanup []string
		confirmText := i18n.Text("agentTools.confirmOpen")
		if view.retryPreview {
			confirmText = i18n.Text("agentTools.confirmRetry")
		}
		modal := adaptiveModal(c, &view.confirm, agentToolTitle(plan.Request, plan.Title), detailWidth).OkText(confirmText).CancelText(i18n.Text("hooks.cancel"))
		scrollModalBody(c, modal, true, func() {
			ui.Column(c, func() {
				target := i18n.Text("picker.local")
				if host := w.state.SSHHost(plan.HostID); host != nil {
					target = "SSH · " + host.Name
				}
				ui.Text(c, target+" · "+plan.Source)
				ui.Scroll(c, func() {
					ui.Text(c, plan.CommandLabel()).Weight(text.Medium)
					ui.RichText(c, ui.Span{Text: plan.Preview(), Mono: true}).Size(12).Pre()
				}, layout.MaxH(panelBodyHeight(c.Size().H, modalChrome(c, true)+120)), layout.MinW(0))
				if plan.Request.Action == "uninstall" {
					ui.Text(c, i18n.Text("agentTools.retainData")).Secondary()
					for _, item := range plan.Data {
						ui.Key(c, item.Key, func() {
							if choice := view.cleanup[item.Key]; choice != nil {
								if ui.Checkbox(c, agentToolDataLabel(item)+" · "+item.Path, choice).Changed() {
									view.cleanupConfirmed = false
								}
								if *choice {
									cleanup = append(cleanup, item.Key)
								}
							}
						})
					}
					if len(cleanup) > 0 {
						ui.Checkbox(c, i18n.Text("agentTools.confirmCleanup"), &view.cleanupConfirmed)
					}
				}
			}, layout.Gap(8))
		})
		if modal.Ok() {
			if len(cleanup) > 0 && !view.cleanupConfirmed {
				view.confirm = true
				return
			}
			view.confirm = false
			var failed func(error)
			if view.retryPreview {
				failed = func(err error) { w.reportProblem(err.Error()) }
			}
			w.startAgentTool(plan, cleanup, false, failed)
		}
	}
	if view.diagnose {
		finding := view.finding
		modal := adaptiveModal(c, &view.diagnose, i18n.Text("agentTools.pathDiagnosticFor", "tool", finding.Tool.Name), detailWidth).NoFooter()
		scrollModalBody(c, modal, false, func() {
			ui.Column(c, func() {
				if view.remoteHost != "" {
					p := finding.Login
					if p.Path == "" {
						ui.Text(c, i18n.Text("agentTools.sshLoginShell", "path", i18n.Text("agentTools.notFound")))
					} else {
						ui.Text(c, i18n.Text("agentTools.sshLoginShell", "path", p.Path))
					}
					if ui.Button(c, i18n.Text("update.close")).Small().Clicked() {
						view.diagnose = false
					}
					return
				}
				for _, entry := range []struct {
					label    string
					instance agent.Instance
				}{{i18n.Text("agentTools.windowEnvironment"), finding.GUI}, {i18n.Text("agentTools.loginShell"), finding.Login}} {
					path := entry.instance.Path
					if path == "" {
						path = i18n.Text("agentTools.notFound")
					}
					ui.Text(c, entry.label+" · "+path)
					if entry.instance.Path != "" && ui.Button(c, i18n.Text("agentTools.usePath", "environment", entry.label)).Small().Clicked() {
						w.agentToolsCall(ipc.Control{Op: "toolPath", ToolRequest: agent.ToolRequest{AgentID: finding.Tool.ID, Path: path}}, func(ipc.Result) {
							view.diagnose = false
							w.refreshAgentTools(false)
						})
					}
				}
				if ui.Button(c, i18n.Text("update.close")).Small().Clicked() {
					view.diagnose = false
				}
			}, layout.Gap(8))
		})
	}
}
func agentToolTitle(request agent.ToolRequest, fallback string) string {
	tool, ok := agent.Lookup(request.AgentID)
	if !ok {
		return fallback
	}
	switch request.Action {
	case "install":
		return i18n.Text("agentTools.installTool", "tool", tool.Name)
	case "update":
		return i18n.Text("agentTools.updateTool", "tool", tool.Name)
	case "uninstall":
		return i18n.Text("agentTools.uninstallTool", "tool", tool.Name)
	default:
		return fallback
	}
}

func agentToolDataLabel(item agent.ToolDataPath) string {
	switch item.Key {
	case "config":
		return i18n.Text("agentTools.cleanupConfig")
	case "sessions":
		return i18n.Text("agentTools.cleanupSessions")
	case "archive":
		return i18n.Text("agentTools.cleanupArchive")
	case "history":
		return i18n.Text("agentTools.cleanupHistory")
	default:
		return item.Label
	}
}

func (w *Window) startAgentTool(plan agent.ToolPlan, cleanup []string, picker bool, failed func(error)) {
	view := &w.agentTools
	var previous *agentPicker
	if picker {
		previous = new(w.agentPicker)
	}
	w.runAgentToolsCall(ipc.Control{Op: "toolStart", ToolPlanID: plan.ID, ToolFingerprint: plan.Fingerprint, ToolCleanup: cleanup}, func(r ipc.Result) {
		if r.ToolQueued {
			view.queued = append(view.queued, queuedAgentTool{plan, cleanup, previous})
			if picker {
				w.agentPicker.open = false
				w.openSettingsSection(agentToolsSection)
				view.returnPicker = previous
			}
			return
		}
		w.showAgentToolOperation(agentToolOperation{session: r.SessionID, tab: r.TabID, pane: r.PaneID})
		w.trackToolStart(plan, r, previous)
	}, failed)
}

func (w *Window) trackToolStart(plan agent.ToolPlan, r ipc.Result, picker *agentPicker) {
	view := &w.agentTools
	if view.operations == nil {
		view.operations = make(map[string]trackedAgentTool)
	}
	view.operations[r.PaneID] = trackedAgentTool{r.SessionID, r.TabID, r.PaneID, plan.HostID, plan.Request.AgentID, picker}
	if picker != nil && w.view.session == r.SessionID && w.view.tab == r.TabID {
		w.agentPicker.open = false
	}
}

func (w *Window) checkToolOperation() {
	view := &w.agentTools
	for id, job := range view.operations {
		pane := w.state.Session(job.session).Pane(job.pane)
		if pane != nil && pane.Status == model.Running {
			continue
		}
		delete(view.operations, id)
		if job.picker != nil && view.returnPicker == job.picker {
			view.returnPicker = nil
		}
		if job.picker != nil && pane != nil && pane.Status == model.Exited && pane.ExitCode == 0 &&
			!w.settingsOpen && !w.agentPicker.open && w.view.session == job.session && w.view.tab == job.tab {
			w.returnToAgentPicker(job.picker)
		}
		if w.client != nil && w.client.Welcome.Capabilities&ipc.AgentInventoryV1 == 0 {
			view.refresh = append(view.refresh, job)
		}
	}
	if view.pending || !w.agentToolsSupported() {
		return
	}
	for index, item := range view.queued {
		if w.toolInstallerRunning(item.plan) {
			continue
		}
		view.queued = slices.Delete(view.queued, index, index+1)
		if item.picker != nil && view.returnPicker == item.picker {
			view.returnPicker = nil
		}
		w.agentToolsCall(ipc.Control{Op: "toolStart", ToolPlanID: item.plan.ID, ToolFingerprint: item.plan.Fingerprint, ToolCleanup: item.cleanup}, func(r ipc.Result) {
			if r.ToolQueued {
				view.queued = append(view.queued, item)
			} else {
				w.trackToolStart(item.plan, r, item.picker)
			}
		})
		return
	}
	for len(view.refresh) > 0 {
		job := view.refresh[0]
		view.refresh = view.refresh[1:]
		if job.host == view.remoteHost && view.rows != nil {
			w.detectAgentTools(job.agent, false, true)
			return
		}
	}
}

func (w *Window) toolInstallerRunning(plan agent.ToolPlan) bool {
	for _, job := range w.runningAgentTools(plan.HostID) {
		if job.installer == "" || job.installer == plan.InstallerGroup() {
			return true
		}
	}
	return false
}
