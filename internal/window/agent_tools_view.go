package window

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

func (w *Window) agentToolSettings(c *ui.Context) {
	view := &w.agentTools
	if !w.agentToolsSupported() {
		ui.Text(c, "后台服务暂不支持 AI 工具管理").Secondary()
		return
	}
	if w.client.Welcome.Capabilities&ipc.AgentInventoryV1 != 0 && time.Since(view.requestedAt) >= 10*time.Minute ||
		view.rows == nil && !view.pending && !view.refreshing && view.status == "" {
		w.refreshAgentTools(false)
	}
	ui.Row(c, func() {
		ui.Text(c, "AI 工具").Size(16).Weight(text.Semibold).Layout(layout.Grow(1), layout.MinW(0))
		w.agentToolHostMenu(c, view)
		if ui.Button(c, "重新检测").Small().Disabled(view.pending).Clicked() {
			w.detectAgentTools("", false, true)
		}
		if ui.Button(c, "检查更新").Small().Disabled(view.pending).Clicked() {
			w.refreshAgentTools(true)
		}
	}, layout.Middle(), layout.Gap(6))

	installed, updates := 0, 0
	for _, item := range view.rows {
		if item.Selected().Path != "" {
			installed++
			if item.Update != "" {
				updates++
			}
		}
	}
	ui.Row(c, func() {
		placeholder := "搜索 Agent 或命令"
		if len(view.rows) > 0 {
			placeholder = fmt.Sprintf("搜索 %d 个工具", len(view.rows))
		}
		ui.Input(c, &view.query).A11yLabel("筛选 AI 工具").Placeholder(placeholder).Prefix(lucide.Search).
			Size(ui.Small).Layout(layout.Grow(1), layout.MinW(0)).Changed()
		if view.filter == "" {
			view.filter = "all"
		}
		for _, option := range []struct{ key, label string }{
			{"all", "全部"}, {"installed", fmt.Sprintf("已安装 %d", installed)},
			{"updates", fmt.Sprintf("可更新 %d", updates)}, {"missing", fmt.Sprintf("未安装 %d", len(view.rows)-installed)},
		} {
			button := ui.Button(c, option.label).Small()
			if view.filter == option.key {
				button.Primary()
			}
			if button.Clicked() {
				view.filter = option.key
				c.Invalidate()
			}
		}
	}, layout.Gap(6), layout.Middle())
	if view.pending || view.refreshing {
		ui.Text(c, "正在查询…").Size(12).Secondary()
	}
	if view.status != "" {
		ui.Text(c, view.status).Size(12).Secondary()
	}
	if view.returnPicker && ui.Button(c, "返回新建选择").Small().Clicked() {
		w.returnToAgentPicker()
	}
	running := w.runningAgentTools(view.remoteHost)
	var ready, missing []agent.Inventory
	for _, item := range pickerMatches(view.rows, view.query) {
		switch {
		case item.Selected().Path == "":
			if view.filter == "all" || view.filter == "missing" {
				missing = append(missing, item)
			}
		case view.filter != "missing" && (view.filter != "updates" || item.Update != ""):
			ready = append(ready, item)
		}
	}
	w.agentToolsCard(c, "已安装", ready, running)
	w.agentToolsCard(c, "未安装", missing, running)
	if len(ready)+len(missing) == 0 && !view.pending && view.rows != nil {
		ui.Text(c, "没有符合筛选条件的工具").Secondary()
	}
}

func (w *Window) agentToolHostMenu(c *ui.Context, view *agentToolsView) {
	type target struct{ host, session, tab string }
	targets := []target{{}}
	items := []ui.MenuItem{{Key: "0", Label: "本机", Icon: lucide.House}}
	label, icon := "本机", lucide.House
	seen := make(map[string]bool)
	if w.remoteToolsAvailable() {
		for _, session := range w.state.Sessions {
			for _, tab := range session.Tabs {
				host := w.state.SSHHost(tab.HostID)
				if tab.Kind != model.SSHTab || host == nil || seen[tab.HostID] ||
					!slices.ContainsFunc(tab.Panes, func(p model.Pane) bool { return p.Status == model.Running && p.Command.Kind != model.ToolOperation }) {
					continue
				}
				seen[tab.HostID] = true
				name := "SSH · " + host.Name
				items = append(items, ui.MenuItem{Key: fmt.Sprint(len(targets)), Label: name, Icon: lucide.Server})
				targets = append(targets, target{tab.HostID, session.ID, tab.ID})
			}
		}
	}
	if view.remoteHost != "" {
		label, icon = "SSH", lucide.Server
		if host := w.state.SSHHost(view.remoteHost); host != nil {
			label += " · " + host.Name
		}
	}
	choice := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Disabled(view.pending).Body(func() {
		ui.Row(c, func() {
			ui.Icon(c, icon).Size(13).Color(c.Theme.TextSecondary)
			ui.Text(c, label).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MaxW(120))
			ui.Icon(c, lucide.ChevronDown).Size(12).Color(c.Theme.TextSecondary)
		}, layout.H(28), layout.Middle(), layout.Gap(5), layout.PadVH(0, 7)).Border(1, c.Theme.BorderSecondary).Radius(6)
	}).Clicked()
	var index int
	if _, err := fmt.Sscan(choice, &index); err != nil || index < 0 || index >= len(targets) {
		return
	}
	selected := targets[index]
	view.remoteHost, view.remoteSession, view.remoteTab = selected.host, selected.session, selected.tab
	cached := w.agentPickerInventory[view.inventoryHost()]
	view.rows, view.refreshing = cached.Agents, cached.Refreshing
	view.requestedAt = time.Time{}
	w.refreshAgentTools(false)
}

type agentToolOperation struct {
	session, tab, pane, title, installer string
}

func (w *Window) runningAgentTools(host string) map[agent.ID]agentToolOperation {
	running := make(map[agent.ID]agentToolOperation)
	for _, session := range w.state.Sessions {
		for _, tab := range session.Tabs {
			if tab.HostID != host {
				continue
			}
			for _, pane := range tab.Panes {
				if pane.Status == model.Running && pane.Command.Kind == model.ToolOperation {
					running[pane.Command.AgentName] = agentToolOperation{session.ID, tab.ID, pane.ID, pane.Command.Text, pane.Command.Installer}
				}
			}
		}
	}
	return running
}

func (w *Window) agentToolsCard(c *ui.Context, title string, rows []agent.Inventory, running map[agent.ID]agentToolOperation) {
	if len(rows) == 0 {
		return
	}
	ui.Column(c, func() {
		ui.Text(c, title).Size(12).Weight(text.Semibold).Secondary()
		ui.Column(c, func() {
			for i, item := range rows {
				if i != 0 {
					pickerDivider(c)
				}
				ui.Key(c, string(item.Tool.ID), func() { w.agentToolRow(c, item, running[item.Tool.ID]) })
			}
		}).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(10).Clip()
	}, layout.Gap(6))
}

func (w *Window) agentToolRow(c *ui.Context, item agent.Inventory, operation agentToolOperation) {
	view := &w.agentTools
	selected := item.Selected()
	installed := selected.Path != ""
	teams := item.Tool.ID == "claude-agent-teams"
	description, version := agent.InstallHint(item.Tool.ID), "—"
	var fullDescription string
	if installed {
		source := map[string]string{"npm": "npm", "brew": "Homebrew", "brew-cask": "Homebrew cask", "winget": "WinGet"}[selected.Source]
		path := selected.Path
		if view.remoteHost == "" {
			path = homePath(w.home, path)
		}
		description, fullDescription = compactDirectoryLabel(path), selected.Path
		if source != "" {
			description = source + " · " + path
		}
		if item.Status == "different" {
			description = "检测到两个路径 · " + description
		}
		version = selected.Version
		if version == "" {
			version = "版本未知"
		}
	}
	if teams && !installed {
		description = "随 Claude Code 提供"
	}
	if operation.pane != "" {
		description = operation.title + " · 点击进度查看终端"
		fullDescription = ""
	}
	var queued string
	for _, job := range view.queued {
		if job.plan.HostID == view.remoteHost && job.plan.Request.AgentID == item.Tool.ID {
			queued = job.plan.ID
			break
		}
	}
	if queued != "" {
		description = "排队中 · 等待安装器可用"
		fullDescription = ""
	}
	tool := item.Tool
	ui.Row(c, func() {
		agentBadge(c, tool.ID, 24)
		ui.Column(c, func() {
			ui.Text(c, tool.Name).Weight(text.Medium).NoWrap().Ellipsis()
			tip := fullDescription
			if tip == "" {
				tip = description
			}
			ui.Tooltip(c, tip, func() {
				ui.Text(c, description).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0))
			})
			if installed && operation.pane == "" && queued == "" {
				ui.Text(c, agentSessionSupportLabel(tool.ID, view.remoteHost != "")).Size(11).Secondary().NoWrap().Ellipsis()
			}
		}, layout.Grow(1), layout.MinW(0), layout.Gap(2))
		ui.Column(c, func() {
			ui.Text(c, version).Size(12).Secondary().NoWrap()
			if item.Update != "" {
				ui.Text(c, "→ "+item.Update).Size(11).Color(c.Theme.Primary.Base).NoWrap()
			}
		}, layout.W(88))
		if queued != "" && operation.pane == "" {
			ui.Text(c, "排队中").Size(12).Secondary().Layout(layout.W(94))
			ui.Row(c, func() {
				if ui.Button(c, "取消排队").Small().Clicked() {
					view.queued = slices.DeleteFunc(view.queued, func(item queuedAgentTool) bool { return item.plan.ID == queued })
					c.Invalidate()
				}
			}, layout.W(132), layout.End(), layout.Middle())
			return
		}
		if operation.pane != "" {
			bar := ui.Row(c, func() {
				ui.Progress(c, 0).Indeterminate().HideInfo().StrokeWidth(4).Width(85)
			}, layout.W(94), layout.H(28), layout.Middle()).
				Semantics(a11y.RoleButton, "查看终端 · "+tool.Name)
			if bar.Focusable(input.CursorPointer).Clicked {
				w.showAgentToolOperation(operation)
			}
			ui.Row(c, func() {
				if ui.Button(c, "停止").Small().Clicked() {
					w.interruptAgentTool(operation)
				}
			}, layout.W(132), layout.End(), layout.Middle())
			return
		}
		ui.Row(c, func() {
			ui.Tag(c, "终端").Color("outline").Size(ui.Small)
			if view.remoteHost == "" && w.chatPickerCapable(tool.ID) {
				ui.Tag(c, "聊天").Color("outline").Size(ui.Small)
			}
		}, layout.W(94), layout.Gap(4))
		ui.Row(c, func() {
			switch {
			case teams:
				if ui.Button(c, "管理 Claude").Small().Clicked() {
					view.query, view.filter = "Claude", "all"
				}
			case !installed:
				if ui.Button(c, "安装").A11yLabel("安装 " + tool.Name).Small().Disabled(view.pending).Clicked() {
					w.previewAgentTool(item, "install")
				}
			case item.Update != "":
				if ui.Button(c, "更新").A11yLabel("更新 " + tool.Name).Small().Primary().Disabled(view.pending).Clicked() {
					w.previewAgentTool(item, "update")
				}
			case item.Status == "different":
				if ui.Button(c, "查看路径").Small().Clicked() {
					view.finding, view.diagnose = item, true
				}
			default:
				if ui.Button(c, "文档").A11yLabel(tool.Name + " 文档").Small().Clicked() {
					w.openAgentToolDocs(tool)
				}
			}
			w.agentToolRowMenu(c, item, installed, teams)
		}, layout.W(132), layout.End(), layout.Middle(), layout.Gap(4))
	}, layout.H(52), layout.Middle(), layout.Gap(8), layout.PadVH(0, 12))
}

func (w *Window) agentToolRowMenu(c *ui.Context, item agent.Inventory, installed, teams bool) {
	view := &w.agentTools
	items := []ui.MenuItem{
		{Key: "path", Label: "PATH 诊断", Icon: lucide.Terminal},
		{Key: "docs", Label: "打开文档", Icon: lucide.ExternalLink},
	}
	if installed {
		items = append(items, ui.MenuItem{Key: "default", Label: "设为默认", Icon: lucide.Check})
		if !teams {
			items = append(items, ui.MenuItem{Key: "update", Label: "预览更新命令"}, ui.MenuItem{Key: "remove", Label: "卸载…", Danger: true})
		}
	} else if !teams {
		items = append(items, ui.MenuItem{Key: "copy", Label: "复制安装命令", Icon: lucide.Copy})
	}
	switch ui.Dropdown(c, items).Trigger(ui.TriggerClick).Disabled(view.pending).Body(func() {
		ui.IconButton(c, lucide.Ellipsis, item.Tool.Name+" 操作").Size(26, 15)
	}).Clicked() {
	case "path":
		view.finding, view.diagnose = item, true
	case "docs":
		w.openAgentToolDocs(item.Tool)
	case "update":
		w.previewAgentTool(item, "update")
	case "remove":
		w.previewAgentTool(item, "uninstall")
	case "copy":
		windows := view.remoteHost == "" && runtime.GOOS == "windows"
		w.requestAgentToolPlan(item, "install", func(plan agent.ToolPlan) {
			w.manager.app.Post(func() {
				view.status = "已复制安装命令"
				if err := clipboard.WriteText(w.manager.app, agentToolShellCommand(plan, windows)); err != nil {
					view.status = err.Error()
				}
				w.invalidate()
			})
		})
	case "default":
		w.agentToolsCall(ipc.Control{Op: "agentDefault", AgentName: item.Tool.ID, SessionID: view.remoteSession, TabID: view.remoteTab}, func(ipc.Result) {
			view.status = item.Tool.Name + " 已设为默认"
		})
	}
}

func agentToolShellCommand(plan agent.ToolPlan, windows bool) string {
	args := append([]string{plan.Executable}, plan.Args...)
	for i, arg := range args {
		if windows {
			args[i] = "'" + strings.ReplaceAll(arg, "'", "''") + "'"
		} else {
			args[i] = "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
		}
	}
	if windows {
		return "& " + strings.Join(args, " ")
	}
	return strings.Join(args, " ")
}

func (w *Window) openAgentToolDocs(tool agent.Descriptor) {
	w.manager.app.Post(func() {
		if err := shell.OpenURL(w.manager.app, tool.Docs); err != nil {
			w.agentTools.status = err.Error()
			w.invalidate()
		}
	})
}

func (w *Window) showAgentToolOperation(operation agentToolOperation) {
	w.closeSettings()
	w.showSession(operation.session)
	w.activateTabLocally(operation.tab)
	w.setPane(operation.pane)
}

func (w *Window) interruptAgentTool(operation agentToolOperation) {
	if w.client == nil {
		return
	}
	remote := w.client
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 8*time.Second)
		defer cancel()
		stream, err := remote.Attach(ctx, operation.pane, true)
		if err == nil {
			defer stream.Close()
			_, err = stream.Write([]byte{3})
		}
		if err != nil {
			w.post(func() { w.agentTools.status = err.Error() })
		}
	}()
}

func agentSessionSupportLabel(id agent.ID, remote bool) string {
	support := agent.SessionSupportFor(id)
	if remote {
		return "终端提醒与屏幕推测"
	}
	if support.Resume == agent.Unsupported {
		return "不支持续接或分叉 · 终端提醒"
	}
	if support.Resume == agent.Unverified {
		return "续接与分叉待验证 · 终端提醒"
	}
	if support.Fork != agent.Supported {
		return "可续接 · 分叉待验证"
	}
	return "可续接 · 可分叉"
}
