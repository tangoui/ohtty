package window

import (
	"context"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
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
			w.reportProblem("未能生成工具预览，请重试")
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
		confirmText := "确认并打开终端"
		if view.retryPreview {
			confirmText = "确认并在此标签重试"
		}
		modal := adaptiveModal(c, &view.confirm, plan.Title, detailWidth).OkText(confirmText).CancelText("取消")
		scrollModalBody(c, modal, true, func() {
			ui.Column(c, func() {
				target := "本机"
				if host := w.state.SSHHost(plan.HostID); host != nil {
					target = "SSH · " + host.Name
				}
				ui.Text(c, target+" · "+plan.Source)
				ui.Scroll(c, func() {
					ui.Text(c, plan.CommandLabel()).Weight(text.Medium)
					ui.RichText(c, ui.Span{Text: plan.Preview(), Mono: true}).Size(12).Pre()
				}, layout.MaxH(panelBodyHeight(c.Size().H, modalChrome(c, true)+120)), layout.MinW(0))
				if plan.Request.Action == "uninstall" {
					ui.Text(c, "默认保留工具配置与对话历史。").Secondary()
					for _, item := range plan.Data {
						ui.Key(c, item.Key, func() {
							if choice := view.cleanup[item.Key]; choice != nil {
								if ui.Checkbox(c, item.Label+" · "+item.Path, choice).Changed() {
									view.cleanupConfirmed = false
								}
								if *choice {
									cleanup = append(cleanup, item.Key)
								}
							}
						})
					}
					if len(cleanup) > 0 {
						ui.Checkbox(c, "确认清理所选用户数据", &view.cleanupConfirmed)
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
		modal := adaptiveModal(c, &view.diagnose, finding.Tool.Name+" · PATH 诊断", detailWidth).NoFooter()
		scrollModalBody(c, modal, false, func() {
			ui.Column(c, func() {
				if view.remoteHost != "" {
					p := finding.Login
					if p.Path == "" {
						ui.Text(c, "SSH 登录 Shell · 未找到")
					} else {
						ui.Text(c, "SSH 登录 Shell · "+p.Path)
					}
					if ui.Button(c, "关闭").Small().Clicked() {
						view.diagnose = false
					}
					return
				}
				for _, entry := range []struct {
					label    string
					instance agent.Instance
				}{{"窗口启动环境", finding.GUI}, {"登录 Shell", finding.Login}} {
					path := entry.instance.Path
					if path == "" {
						path = "未找到"
					}
					ui.Text(c, entry.label+" · "+path)
					if entry.instance.Path != "" && ui.Button(c, "使用"+entry.label+"路径").Small().Clicked() {
						w.agentToolsCall(ipc.Control{Op: "toolPath", ToolRequest: agent.ToolRequest{AgentID: finding.Tool.ID, Path: path}}, func(ipc.Result) {
							view.diagnose = false
							w.refreshAgentTools(false)
						})
					}
				}
				if ui.Button(c, "关闭").Small().Clicked() {
					view.diagnose = false
				}
			}, layout.Gap(8))
		})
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
				w.openSettingsSection("AI 工具")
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
