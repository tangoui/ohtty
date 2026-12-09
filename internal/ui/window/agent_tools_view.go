package window

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

func (w *Window) agentToolSettings(c *ui.Context) {
	view := &w.agentTools
	if !w.agentToolsSupported() {
		ui.Text(c, i18n.Text("agentTools.unsupported")).Secondary()
		return
	}
	if w.client.Welcome.Capabilities&ipc.AgentInventoryV1 != 0 && time.Since(view.requestedAt) >= 10*time.Minute ||
		view.rows == nil && !view.pending && !view.refreshing && view.status == "" {
		w.refreshAgentTools(false)
	}
	ui.Row(c, func() {
		if view.returnPicker != nil && ui.Button(c, i18n.Text("agentTools.back")).Small().Text().Icon(lucide.ArrowLeft).
			A11yLabel(i18n.Text("chat.returnToPicker")).Clicked() {
			w.returnToAgentPicker(view.returnPicker)
		}
		ui.Text(c, i18n.Text("agentTools.title")).Size(16).Weight(text.Semibold).NoWrap().Layout(layout.Grow(1), layout.MinW(0))
		w.agentToolHostMenu(c, view)
		if ui.Button(c, i18n.Text("agentTools.redetect")).Small().Disabled(view.pending).Clicked() {
			w.detectAgentTools("", false, true)
		}
		if ui.Button(c, i18n.Text("agentTools.checkUpdates")).Small().Disabled(view.pending).Clicked() {
			w.refreshAgentTools(true)
		}
	}, layout.Middle(), layout.Gap(8))

	if view.filter == "" {
		view.filter = "all"
	}
	ui.Row(c, func() {
		ui.Input(c, &view.query).A11yLabel(i18n.Text("agentTools.filter")).Placeholder(i18n.Text("agentTools.search")).Prefix(lucide.Search).
			Size(ui.Small).Layout(layout.Grow(1), layout.MinW(70)).Changed()
		ui.Segmented(c, &view.filter, []ui.Option{
			{Value: "all", Label: i18n.Text("agentTools.all")},
			{Value: "installed", Label: i18n.Text("agentTools.installed")},
			{Value: "updates", Label: i18n.Text("agentTools.updates")},
			{Value: "missing", Label: i18n.Text("agentTools.missing")},
		}).Size(ui.Small).A11yLabel(i18n.Text("agentTools.toolStatus")).Changed()
		status := ""
		if view.pending || view.refreshing {
			status = i18n.Text("agentTools.searching")
		} else if !view.lastUpdateCheck.IsZero() {
			status = i18n.Text("agentTools.lastChecked", "time", view.lastUpdateCheck.Local().Format("15:04"))
		}
		if status != "" {
			ui.Text(c, status).Size(11).Secondary().NoWrap().Layout(layout.Shrink(0))
		}
	}, layout.Gap(8), layout.Middle())
	if view.status != "" {
		ui.Text(c, view.status).Size(12).Secondary()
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
	w.agentToolsCard(c, i18n.Text("agentTools.installed"), ready, running)
	w.agentToolsCard(c, i18n.Text("agentTools.missing"), missing, running)
	if len(ready)+len(missing) == 0 && !view.pending && view.rows != nil {
		ui.Text(c, i18n.Text("agentTools.empty")).Secondary()
	}
}

func (w *Window) agentToolHostMenu(c *ui.Context, view *agentToolsView) {
	type target struct{ host, session, tab string }
	targets := []target{{}}
	items := []ui.MenuItem{{Key: "0", Label: i18n.Text("picker.local"), Icon: lucide.House}}
	label, icon := i18n.Text("picker.local"), lucide.House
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
	choice := dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick).Disabled(view.pending), func() {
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
	w.selectAgentToolHost(selected.host, selected.session, selected.tab)
}

func (w *Window) selectAgentToolHost(host, session, tab string) {
	view := &w.agentTools
	view.remoteHost, view.remoteSession, view.remoteTab = host, session, tab
	cached := w.agentPickerInventory[view.inventoryHost()]
	view.rows, view.refreshing = cached.Agents, cached.Refreshing
	view.requestedAt, view.lastUpdateCheck = time.Time{}, time.Time{}
	if cached.UpdatesChecked && !cached.Refreshing && cached.Problem == "" {
		view.lastUpdateCheck = cached.At
	}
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
					title := agentToolTitle(pane.Command.ToolOperationRequest(), pane.Command.Text)
					running[pane.Command.AgentName] = agentToolOperation{session.ID, tab.ID, pane.ID, title, pane.Command.Installer}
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
		description, fullDescription = path, selected.Path
		if source != "" {
			description = source + " · " + description
		}
		if item.Status == "different" {
			description = i18n.Text("agentTools.twoPaths", "detail", description)
		}
		version = selected.Version
		if version == "" {
			version = i18n.Text("agentTools.unknownVersion")
		}
	}
	if teams && !installed {
		description = i18n.Text("agentTools.includedInClaude")
	}
	if operation.pane != "" {
		description = i18n.Text("agentTools.runningDescription", "operation", operation.title)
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
		description = i18n.Text("agentTools.queueDescription")
		fullDescription = ""
	}
	tool := item.Tool
	terminalLabel, chatLabel := i18n.Text("chat.surfaceTerminal"), i18n.Text("chat.surfaceChat")
	chips := newAgentToolChips(c, terminalLabel, chatLabel, i18n.Text("agentTools.docs"), i18n.Text("agentTools.install"),
		i18n.Text("agentTools.update"), i18n.Text("chat.stop"))
	const badgeGap = 4
	badgeWidth := 2*chips.width + badgeGap
	ui.Row(c, func() {
		agentBadge(c, tool.ID, 24)
		ui.Column(c, func() {
			ui.Text(c, tool.Name).Weight(text.Medium).NoWrap().Ellipsis()
			if fullDescription == "" {
				ui.Text(c, description).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0))
			} else {
				agentToolPath(c, description, fullDescription)
			}
			if installed && operation.pane == "" && queued == "" {
				ui.Text(c, agentSessionSupportLabel(tool.ID, view.remoteHost != "")).Size(11).Secondary().NoWrap().Ellipsis()
			}
		}, layout.Grow(1), layout.MinW(0), layout.Gap(3))
		ui.Column(c, func() {
			ui.Text(c, version).Size(12).Secondary().NoWrap().Ellipsis()
			if item.Update != "" {
				ui.Text(c, "→ "+item.Update).Size(11).Color(c.Theme.Primary.Base).NoWrap().Ellipsis()
			}
		}, layout.W(80), layout.MinH(32), layout.Shrink(0), layout.Gap(2), layout.JustifyContent(layout.JustifyCenter))
		ui.Row(c, func() {
			switch {
			case operation.pane != "":
				bar := ui.Row(c, func() {
					ui.Progress(c, 0).Indeterminate().HideInfo().StrokeWidth(4).Width(70)
				}, layout.H(28), layout.Middle()).Semantics(a11y.RoleButton, i18n.Text("agentTools.viewTerminalFor", "tool", tool.Name))
				if bar.Focusable(input.CursorPointer).Clicked {
					w.showAgentToolOperation(operation)
				}
			case queued != "":
				ui.Text(c, i18n.Text("agentTools.queued")).Size(12).Secondary().NoWrap()
			default:
				chips.tag(c, terminalLabel)
				if view.remoteHost == "" && w.chatPickerCapable(tool.ID) {
					chips.tag(c, chatLabel)
				}
			}
		}, layout.W(badgeWidth), layout.Shrink(0), layout.Gap(badgeGap), layout.Middle())
		ui.Row(c, func() {
			chips.buttons(c, func() {
				switch {
				case operation.pane != "":
					if ui.Button(c, i18n.Text("chat.stop")).Small().Layout(layout.MinW(chips.width)).Clicked() {
						w.interruptAgentTool(operation)
					}
				case queued != "":
					if ui.Button(c, i18n.Text("agentTools.cancelQueue")).Small().Layout(layout.MinW(chips.width)).Clicked() {
						view.queued = slices.DeleteFunc(view.queued, func(item queuedAgentTool) bool {
							if item.plan.ID != queued {
								return false
							}
							if item.picker != nil && view.returnPicker == item.picker {
								view.returnPicker = nil
							}
							return true
						})
						c.Invalidate()
					}
				case !installed && !teams:
					if ui.Button(c, i18n.Text("agentTools.install")).A11yLabel(i18n.Text("agentTools.installTool", "tool", tool.Name)).Small().Layout(layout.MinW(chips.width)).Disabled(view.pending).Clicked() {
						w.previewAgentTool(item, "install")
					}
				case item.Update != "":
					if ui.Button(c, i18n.Text("agentTools.update")).A11yLabel(i18n.Text("agentTools.updateTool", "tool", tool.Name)).Small().Layout(layout.MinW(chips.width)).Primary().Disabled(view.pending).Clicked() {
						w.previewAgentTool(item, "update")
					}
				case item.Status == "different":
					if ui.Button(c, i18n.Text("agentTools.viewPath")).Small().Layout(layout.MinW(chips.width)).Clicked() {
						view.finding, view.diagnose = item, true
					}
				default:
					if ui.Button(c, i18n.Text("agentTools.docs")).A11yLabel(i18n.Text("agentTools.toolDocs", "tool", tool.Name)).Small().Layout(layout.MinW(chips.width)).Clicked() {
						w.openAgentToolDocs(tool)
					}
				}
			})
		}, layout.MinW(chips.width), layout.Shrink(0), layout.Middle())
		ui.Row(c, func() {
			if operation.pane == "" && queued == "" {
				w.agentToolRowMenu(c, item, installed, teams)
			}
		}, layout.W(26), layout.Shrink(0), layout.Middle())
	}, layout.MinH(60), layout.Middle(), layout.Gap(10), layout.PadVH(10, 12))
}

// agentToolChips draws a tool row's capability tags and its action button
// as chips of one size: the same width, height, font and corners.
type agentToolChips struct {
	width float32
	th    theme.Theme // the tag theme, resolved once per row
	style text.Style  // the tag label style
}

// agentToolChipHeight is the default tag height, which the button matches.
const agentToolChipHeight = 22

// newAgentToolChips sizes the chips to fit the widest of labels.
func newAgentToolChips(c *ui.Context, labels ...string) agentToolChips {
	th := *c.ThemeFor(theme.CompTag)
	style := c.TextStyle(th.FontSizeSM, text.Regular)
	if weight := th.Components.Tag.FontWeight; weight > 0 {
		style.Weight = text.Weight(weight)
	}
	var widest float32
	for _, label := range labels {
		widest = max(widest, text.Width(label, style))
	}
	return agentToolChips{width: widest + 2*th.Components.Tag.PaddingInline + 2, th: th, style: style}
}

// tag draws an outlined tag padded out to the chip width.
func (k agentToolChips) tag(c *ui.Context, label string) {
	th := *c.Theme
	th.Components.Tag.PaddingInline = max(0, (k.width-2-text.Width(label, k.style))/2)
	ui.ConfigProvider(c).Theme(&th).Body(func() { ui.Tag(c, label).Color("outline") })
}

// buttons renders body's small buttons in the tags' size, font and corners.
func (k agentToolChips) buttons(c *ui.Context, body func()) {
	th := *c.Theme
	th.ControlHeightSM = agentToolChipHeight
	button := &th.Components.Button
	button.ContentFontSizeSM = k.th.FontSizeSM
	button.FontWeight = int(k.style.Weight)
	button.RadiusSM = max(k.th.Components.Tag.Radius, 0.01)
	button.PaddingInlineSM = k.th.Components.Tag.PaddingInline
	ui.ConfigProvider(c).Theme(&th).Body(body)
}

func agentToolPath(c *ui.Context, description, path string) {
	ui.Tooltip(c, path, func() {
		ui.Row(c, func() {
			head, tail := description, ""
			if split := strings.LastIndexAny(description, "/\\"); split > 0 {
				head, tail = description[:split], description[split:]
			}
			ui.Text(c, head).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0))
			if tail != "" {
				ui.Text(c, tail).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.Shrink(0), layout.MaxW(100))
			}
		}, layout.MinW(0), layout.Stretch()).Clip().Semantics(a11y.RoleText, description)
	}).Style(layout.MinW(0), layout.Stretch())
}

func (w *Window) agentToolRowMenu(c *ui.Context, item agent.Inventory, installed, teams bool) {
	view := &w.agentTools
	items := []ui.MenuItem{
		{Key: "path", Label: i18n.Text("agentTools.pathDiagnostic"), Icon: lucide.Terminal},
		{Key: "docs", Label: i18n.Text("agentTools.openDocs"), Icon: lucide.ExternalLink},
	}
	if teams {
		items = append(items, ui.MenuItem{Key: "manage", Label: i18n.Text("agentTools.manageClaude")})
	}
	if installed {
		items = append(items, ui.MenuItem{Key: "default", Label: i18n.Text("agentTools.setDefault"), Icon: lucide.Check})
		if !teams {
			items = append(items, ui.MenuItem{Key: "update", Label: i18n.Text("agentTools.previewUpdate")}, ui.MenuItem{Key: "remove", Label: i18n.Text("agentTools.uninstallMenu"), Danger: true})
		}
	} else if !teams {
		items = append(items, ui.MenuItem{Key: "copy", Label: i18n.Text("agentTools.copyInstall"), Icon: lucide.Copy})
	}
	switch dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick).Disabled(view.pending), func() {
		ui.IconButton(c, lucide.Ellipsis, i18n.Text("agentTools.toolActions", "tool", item.Tool.Name)).Size(26, 15)
	}).Clicked() {
	case "manage":
		view.query, view.filter = "Claude", "all"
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
				view.status = i18n.Text("agentTools.copiedInstall")
				if err := clipboard.WriteText(w.manager.app, agentToolShellCommand(plan, windows)); err != nil {
					view.status = err.Error()
				}
				w.invalidate()
			})
		})
	case "default":
		w.agentToolsCall(ipc.Control{Op: "agentDefault", AgentName: item.Tool.ID, SessionID: view.remoteSession, TabID: view.remoteTab}, func(ipc.Result) {
			view.status = i18n.Text("agentTools.toolSetDefault", "tool", item.Tool.Name)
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
		return i18n.Text("agentTools.remoteSupport")
	}
	if support.Resume == agent.Unsupported {
		return i18n.Text("agentTools.noSessionSupport")
	}
	if support.Resume == agent.Unverified {
		return i18n.Text("agentTools.unverifiedSessionSupport")
	}
	if support.Fork != agent.Supported {
		return i18n.Text("agentTools.resumeSupport")
	}
	return i18n.Text("agentTools.resumeAndFork")
}
