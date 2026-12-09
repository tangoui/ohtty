package window

import (
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

func (w *Window) toolOperationFooter(c *ui.Context, session *model.Session, tab *model.Tab, pane model.Pane, width float32) {
	action, _, _ := strings.Cut(pane.Command.Text, " ")
	request := pane.Command.ToolOperationRequest()
	status, color, glyph := i18n.Text("agentTools.operationComplete", "operation", action), c.Theme.Success.Text, lucide.CircleCheck
	switch request.Action {
	case "install":
		status = i18n.Text("agentTools.installComplete")
	case "update":
		status = i18n.Text("agentTools.updateComplete")
	case "uninstall":
		status = i18n.Text("agentTools.uninstallComplete")
	}
	failed := pane.ToolOperationFailed()
	if failed {
		status, color, glyph = i18n.Text("agentTools.operationFailed", "code", pane.ExitCode), c.Theme.Error.Text, lucide.CircleAlert
		if pane.Status == model.Interrupted {
			status = i18n.Text("agentTools.interrupted")
		}
	}
	paintStatus := func() {
		ui.Row(c, func() {
			ui.Icon(c, glyph).Size(13).Color(color)
			ui.Text(c, status).Size(12).Weight(text.Medium).Color(color).NoWrap().Ellipsis().Layout(layout.MinW(0))
		}, layout.Grow(1), layout.MinW(0), layout.Gap(6), layout.Middle())
	}
	paintActions := func() {
		ui.Row(c, func() {
			if failed {
				if ui.Button(c, i18n.Text("chat.retry")).Small().Primary().Disabled(!w.agentToolsSupported() || w.agentTools.pending).Clicked() {
					w.previewAgentToolRetry(session.ID, tab.ID, pane.ID)
				}
				if ui.Button(c, i18n.Text("chat.viewAITools")).Small().Clicked() {
					w.openToolOperationSettings(session.ID, tab, nil)
				}
				return
			}
			tool, known := agent.Lookup(pane.Command.AgentName)
			if known && request.Action != "uninstall" &&
				ui.Button(c, i18n.Text("agentTools.openTool", "tool", tool.Name)).Small().Primary().Disabled(w.client == nil || w.busy).Clicked() {
				w.openToolOperationAgent(session, tab, pane)
			}
			if ui.Button(c, i18n.Text("agentTools.closeTab")).Small().Disabled(w.client == nil || w.busy).Clicked() {
				w.closeTab(tab.ID)
			}
		}, layout.End(), layout.Middle(), layout.Gap(6), layout.WrapItems())
	}
	bar := func() {
		if width < 320 {
			ui.Column(c, func() {
				paintStatus()
				paintActions()
			}, layout.Gap(6))
		} else {
			ui.Row(c, func() {
				paintStatus()
				paintActions()
			}, layout.Middle(), layout.Gap(8))
		}
	}
	ui.Column(c, func() { compactControls(c, bar) }, layout.Shrink(0), layout.PadVH(5, 10)).Bg(c.Theme.ItemHoverBg).
		Border(1, c.Theme.BorderSecondary).Radius(8).Semantics(a11y.RoleGroup, i18n.Text("agentTools.operationResult"))
}

func (w *Window) openToolOperationAgent(session *model.Session, tab *model.Tab, pane model.Pane) {
	if tab.Kind != model.SSHTab {
		w.createTabAt(model.Command{Kind: model.AgentTool, AgentName: pane.Command.AgentName}, pane.CurrentDir)
		return
	}
	w.call(ipc.Control{Op: "remoteAgentTerminal", SessionID: session.ID, TabID: tab.ID, PaneID: pane.ID, AgentName: pane.Command.AgentName}, func(result ipc.Result) {
		w.activateTabLocally(result.TabID)
		w.setPane(result.PaneID)
	})
}
