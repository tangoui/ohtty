package window

import (
	"context"
	"time"

	"github.com/tangoui/ohssh/internal/agent"
	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

type agentToolsView struct {
	remoteSession, remoteTab, remoteHost     string
	cleanup                                  map[string]*bool
	cleanupConfirmed                         bool
	rows                                     []agent.Inventory
	query, status                            string
	pending, confirm, diagnose, returnPicker bool
	plan                                     agent.ToolPlan
	finding                                  agent.Inventory
	operationSession, operationPane          string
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
			view.pending = false
			if w.client != remote {
				return
			}
			if err != nil {
				view.status = err.Error()
				if failed != nil {
					failed(err)
				}
				return
			}
			if result.State != nil {
				w.update(*result.State)
			}
			done(result)
		})
	}()
}
func (w *Window) refreshAgentTools(updates bool) {
	view := &w.agentTools
	request := ipc.Control{Op: "agentInventory", AgentProbe: true, AgentUpdates: updates}
	if view.remoteHost != "" {
		request.Op, request.SessionID, request.TabID = "remoteAgentInventory", view.remoteSession, view.remoteTab
	}
	w.agentToolsCall(request, func(r ipc.Result) {
		w.agentTools.rows = r.Agents
		if updates {
			w.agentTools.status = "已检查支持的官方版本渠道"
		}
	})
}
func (w *Window) returnToAgentPicker() {
	w.agentTools.returnPicker = false
	w.closeSettings()
	p := &w.agentPicker
	p.open, p.focus = true, true
	w.requestAgentPickerInventory(true)
}
func (w *Window) agentToolSettings(c *ui.Context) {
	view := &w.agentTools
	if !w.agentToolsSupported() {
		ui.Text(c, "后台服务暂不支持 AI 工具管理").Secondary()
		return
	}
	if view.rows == nil && !view.pending && view.status == "" {
		w.refreshAgentTools(false)
	}
	ui.Column(c, func() {
		ui.Row(c, func() {
			scope := w.tabPickerScope()
			if ui.Button(c, "本机").Small().Disabled(view.pending || view.remoteHost == "").Clicked() {
				view.remoteHost, view.remoteSession, view.remoteTab = "", "", ""
				view.rows = nil
				w.refreshAgentTools(false)
			}
			if w.remoteToolsAvailable() && scope.Host != "local" {
				name := scope.Host
				if host := w.state.SSHHost(scope.Host); host != nil {
					name = host.Name
				}
				if ui.Button(c, "SSH · "+name).Small().Disabled(view.pending || view.remoteHost == scope.Host).Clicked() {
					view.remoteHost, view.remoteSession, view.remoteTab = scope.Host, scope.Session, scope.Tab
					view.rows = nil
					w.refreshAgentTools(false)
				}
			}
		}, layout.Gap(6))
		ui.Row(c, func() {
			ui.Input(c, &view.query).A11yLabel("筛选 AI 工具").Placeholder("搜索 Agent 或命令").Layout(layout.Fill())
			if ui.Button(c, "重新检测").Small().Disabled(view.pending).Clicked() {
				w.refreshAgentTools(false)
			}
			if ui.Button(c, "检查更新").Small().Disabled(view.pending).Clicked() {
				w.refreshAgentTools(true)
			}
		}, layout.Fill(), layout.Gap(6))
		if view.pending {
			ui.Text(c, "正在查询…").Secondary()
		}
		if view.status != "" {
			ui.Text(c, view.status).Secondary()
		}
		if view.returnPicker && ui.Button(c, "返回新建选择").Small().Clicked() {
			w.returnToAgentPicker()
		}
		for _, item := range pickerMatches(view.rows, view.query) {
			ui.Key(c, "ai-tool-"+string(item.Tool.ID), func() { w.agentToolRow(c, item) })
		}
	}, layout.Fill(), layout.Gap(8))
}
func (w *Window) agentToolRow(c *ui.Context, item agent.Inventory) {
	selected := item.Selected()
	description := "未检测到 CLI"
	if selected.Path != "" {
		version := selected.Version
		if version == "" {
			version = "版本未知"
		}
		source := map[string]string{"npm": "npm 全局", "brew": "Homebrew", "brew-cask": "Homebrew cask", "winget": "WinGet"}[selected.Source]
		if source == "" {
			source = "来源待确认"
		}
		description = version + " · " + source + " · " + selected.Path
	}
	if item.Update != "" {
		description += " · 可更新至 " + item.Update
	}
	settingsRow(c, item.Tool.Name, description, func() {
		ui.Row(c, func() {
			if item.Tool.ID == "claude-agent-teams" {
				if ui.Button(c, "管理 Claude").Small().Clicked() {
					w.agentTools.query = "Claude"
				}
			} else if selected.Path == "" {
				if ui.Button(c, "安装…").Small().Disabled(w.agentTools.pending).Clicked() {
					w.previewAgentTool(item, "install")
				}
			} else {
				if ui.Button(c, "更新…").Small().Disabled(w.agentTools.pending).Clicked() {
					w.previewAgentTool(item, "update")
				}
				if ui.Button(c, "卸载…").Small().Disabled(w.agentTools.pending).Clicked() {
					w.previewAgentTool(item, "uninstall")
				}
			}
			if ui.Button(c, "PATH 诊断").Small().Clicked() {
				w.agentTools.finding, w.agentTools.diagnose = item, true
			}
			if ui.Button(c, "文档 ↗").Small().Text().Clicked() {
				w.manager.app.Post(func() {
					if err := shell.OpenURL(w.manager.app, item.Tool.Docs); err != nil {
						w.agentTools.status = err.Error()
						w.invalidate()
					}
				})
			}
		}, layout.Gap(4))
	})
}
func (w *Window) previewAgentTool(item agent.Inventory, action string) {
	request := agent.ToolRequest{AgentID: item.Tool.ID, Action: action, Path: item.Selected().Path}
	call := ipc.Control{Op: "toolPreview", SessionID: w.view.session, Dir: w.defaultDirectory(), ToolRequest: request}
	if view := w.agentTools; view.remoteHost != "" {
		call.Op, call.SessionID, call.TabID = "remoteToolPreview", view.remoteSession, view.remoteTab
	}
	w.agentToolsCall(call, func(result ipc.Result) {
		if result.ToolPlan != nil {
			w.agentTools.plan, w.agentTools.confirm = *result.ToolPlan, true
			w.agentTools.cleanup = make(map[string]*bool)
			w.agentTools.cleanupConfirmed = false
			for _, item := range result.ToolPlan.Data {
				w.agentTools.cleanup[item.Key] = new(bool)
			}
		}
	})
}
func (w *Window) renderAgentToolDialogs(c *ui.Context) {
	view := &w.agentTools
	if view.confirm {
		plan := view.plan
		var cleanup []string
		modal := ui.Modal(c, &view.confirm, plan.Title).Width(620).OkText("确认并打开终端").CancelText("取消")
		modal.Body(func() {
			ui.Column(c, func() {
				target := "本机"
				if host := w.state.SSHHost(plan.HostID); host != nil {
					target = "SSH · " + host.Name
				}
				ui.Text(c, target+" · "+plan.Source)
				ui.Scroll(c, func() { ui.Text(c, plan.Preview()) }, layout.H(84), layout.Fill())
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
			w.startAgentTool(plan, cleanup, w.finishToolStart, nil)
		}
	}
	if view.diagnose {
		finding := view.finding
		modal := ui.Modal(c, &view.diagnose, finding.Tool.Name+" · PATH 诊断").Width(620).NoFooter()
		modal.Body(func() {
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
func (w *Window) startAgentTool(plan agent.ToolPlan, cleanup []string, done func(ipc.Result), failed func(error)) {
	w.runAgentToolsCall(ipc.Control{Op: "toolStart", ToolPlanID: plan.ID, ToolFingerprint: plan.Fingerprint, ToolCleanup: cleanup}, done, failed)
}

func (w *Window) finishToolStart(r ipc.Result) {
	w.closeSettings()
	w.agentTools.operationSession, w.agentTools.operationPane = r.SessionID, r.PaneID
	w.showSession(r.SessionID)
	w.activateTabLocally(r.TabID)
	w.setPane(r.PaneID)
	w.checkToolOperation()
}

func (w *Window) checkToolOperation() {
	view := &w.agentTools
	if view.operationPane == "" {
		return
	}
	session := w.state.Session(view.operationSession)
	if session == nil {
		view.operationPane = ""
		return
	}
	pane := session.Pane(view.operationPane)
	if pane == nil || pane.Status == model.Running {
		return
	}
	view.operationPane = ""
	if pane.Status == model.Exited && pane.ExitCode == 0 && view.returnPicker {
		w.returnToAgentPicker()
		return
	}
	w.refreshAgentTools(false)
	view.status = "工具命令已结束，正在重新检测"
	if pane.ExitCode != 0 || pane.Status == model.Interrupted {
		view.status = "工具命令未完成，请查看终端输出"
	}
}
func (w *Window) renderToolOperationReturn(c *ui.Context) {
	if w.agentTools.returnPicker && w.agentTools.operationSession == w.view.session &&
		ui.Button(c, "查看 AI 工具并返回新建选择").Small().Text().Clicked() {
		w.openSettingsSection("AI 工具")
		w.refreshAgentTools(false)
	}
}
