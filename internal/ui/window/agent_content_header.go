package window

import (
	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

const workspaceAgentIconSize = 16

func (w *Window) agentContentHeader(c *ui.Context, id agent.ID, directory, modelName string, name func(),
	surface string, blocked bool, hint string, toggle, actions func()) {
	location := homePath(w.home, directory)
	meta := compactDirectoryLabel(location) + " · " + modelName + " · " + i18n.Text("chat.currentCLILogin")
	workspaceContentHeader(c, i18n.Text("chat.agentHeader"), func() {
		agentBadge(c, id, workspaceAgentIconSize)
		name()
		ui.Tooltip(c, location, func() {
			ui.Text(c, meta).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0))
		}).Style(layout.Grow(1), layout.MinW(0))
		if actions != nil {
			actions()
		}
		agentSurfaceSwitch(c, surface, blocked, hint, false, toggle)
	})
}

func agentSurfaceSwitch(c *ui.Context, surface string, blocked bool, hint string, compact bool, toggle func()) {
	value := surface
	options := []ui.Option{
		{Label: i18n.Text("chat.surfaceTerminal"), Value: "terminal", Disabled: blocked && surface == "chat"},
		{Label: i18n.Text("chat.surfaceChat"), Value: "chat", Disabled: blocked && surface == "terminal"},
	}
	padding := float32(10)
	label := i18n.Text("chat.surface")
	if compact {
		padding, label = 5, i18n.Text("chat.splitSurface")
	}
	tips := []string{i18n.Text("chat.switchTerminalTooltip"), i18n.Text("chat.switchChatTooltip")}
	if hint != "" {
		tips[1] = hint
	}
	track, selected := theme.Hex("#f1f1f3"), theme.Hex("#ffffff")
	if c.Theme.Dark {
		track, selected = theme.Hex("#252529"), theme.Hex("#35353a")
	}
	ui.ConfigProvider(c).Components(theme.Components{Segmented: theme.SegmentedToken{
		Alias:   theme.Alias{ControlHeightSM: 24, FontSizeSM: 12, BorderRadius: 5, BorderRadiusLG: 7},
		TrackBg: track, TrackPadding: 2, ItemSelectedBg: selected, ItemPaddingInlineSM: padding,
	}}).Body(func() {
		if ui.Segmented(c, &value, options).Size(ui.Small).A11yLabel(label).
			Icons(lucide.Terminal, lucide.CircleDashed).Tooltips(tips...).Changed() {
			toggle()
		}
	})
}

// compactControls renders body with small controls shrunk below the tab
// height so header and footer bars stay lighter than the tab strip.
func compactControls(c *ui.Context, body func()) {
	controlsAtHeight(c, compactControlHeight, body)
}

// controlsAtHeight renders body with small controls set to height.
func controlsAtHeight(c *ui.Context, height float32, body func()) {
	th := *c.Theme
	th.ControlHeightSM = height
	ui.ConfigProvider(c).Theme(&th).Body(body)
}

// compactControlHeight is the button height used in workspace header and
// footer bars; it stays below tabPillHeight.
const compactControlHeight = 24

func workspaceContentHeader(c *ui.Context, label string, body func()) {
	header := ui.Row(c, func() { compactControls(c, body) }, layout.H(32), layout.Shrink(0), layout.Middle(), layout.Gap(8),
		layout.Padding(geom.Insets{Left: 14, Right: 8}))
	header.Semantics(a11y.RoleGroup, label).PaintOver(func(list *paint.List, bounds geom.Rect) {
		list.Fill(geom.R(bounds.X, bounds.Bottom()-1, bounds.W, 1), geom.Radii{}, c.Theme.BorderSecondary)
	})
}

func (w *Window) toolOperationHeader(c *ui.Context, tab *model.Tab) bool {
	for _, pane := range tab.Panes {
		if pane.Command.Kind != model.ToolOperation {
			continue
		}
		job := w.agentTools.operations[pane.ID]
		title := agentToolTitle(pane.Command.ToolOperationRequest(), pane.Command.Text)
		if pane.Status == model.Running {
			title = i18n.Text("chat.runningToolAction", "action", title)
		}
		workspaceContentHeader(c, i18n.Text("chat.toolActionHeader"), func() {
			agentBadge(c, pane.Command.AgentName, workspaceAgentIconSize)
			ui.Text(c, title).Size(12.5).Weight(text.Weight(560)).NoWrap().Ellipsis().Layout(layout.MinW(0))
			ui.Div(c, layout.Grow(1))
			if pane.Status == model.Running && ui.Button(c, i18n.Text("chat.viewAITools")).Small().Icon(lucide.Settings2).Clicked() {
				w.openToolOperationSettings(w.view.session, tab, job.picker)
			}
			if ui.Button(c, i18n.Text("chat.returnToPicker")).Small().Icon(lucide.ArrowLeft).Clicked() {
				if job.picker != nil {
					w.returnToAgentPicker(job.picker)
				} else {
					w.openAgentPicker(w.tabPickerScope())
				}
			}
		})
		return true
	}
	return false
}

func (w *Window) openToolOperationSettings(session string, tab *model.Tab, picker *agentPicker) {
	w.openSettingsSection(agentToolsSection)
	w.agentTools.returnPicker = picker
	if tab.Kind == model.SSHTab {
		w.selectAgentToolHost(tab.HostID, session, tab.ID)
	} else {
		w.selectAgentToolHost("", "", "")
	}
}

func (w *Window) activeTerminalAgent(tab *model.Tab) (*model.Pane, agent.Descriptor) {
	if tab == nil || !tab.IsTerminal() || len(tab.Panes) == 0 {
		return nil, agent.Descriptor{}
	}
	pane := &tab.Panes[0]
	focused := w.view.pane
	if w.view.maximized != "" {
		focused = w.view.maximized
	}
	for i := range tab.Panes {
		if tab.Panes[i].ID == focused {
			pane = &tab.Panes[i]
			break
		}
	}
	if pane.Command.Kind == model.ToolOperation {
		return nil, agent.Descriptor{}
	}
	provider, _ := agent.Lookup(pane.BrandAgent())
	return pane, provider
}

func (w *Window) terminalAgentHeader(c *ui.Context, session *model.Session, tab *model.Tab) {
	pane, provider := w.activeTerminalAgent(tab)
	if pane == nil || provider.ID == "" && !pane.ChatOpen {
		return
	}
	conversation := w.state.Conversations[pane.ConversationID]
	if pane.ChatOpen {
		provider, _ = agent.Lookup(conversation.Key.AgentID)
	}
	directory := conversation.CWD
	if directory == "" {
		directory = pane.AgentDirectory
	}
	if directory == "" {
		directory = w.tabDirectory(*session, *tab)
	}
	if directory == "" {
		directory = pane.CurrentDir
	}
	modelName := conversation.Composer.Model
	if modelName == "" {
		modelName = pane.Command.Model
	}
	var composer *agent.ComposerState
	if view := w.chats[conversation.ID]; view != nil {
		composer = w.composerState(view)
	}
	surface, blocked, hint, toggle := w.paneSurfaceSwitch(session, tab, pane)
	w.agentContentHeader(c, provider.ID, directory, composerModelLabel(composer, modelName), func() {
		ui.Text(c, provider.Name).Size(13).Weight(text.Weight(560)).NoWrap().Ellipsis()
	}, surface, blocked, hint, toggle, nil)
}

func (w *Window) paneSurfaceSwitch(session *model.Session, tab *model.Tab, pane *model.Pane) (string, bool, string, func()) {
	conversation := w.state.Conversations[pane.ConversationID]
	if pane.ChatOpen {
		view := w.chatView(conversation.ID)
		return "chat", w.chatTerminalSwitchBlocked(conversation, view), "", func() {
			w.setPane(pane.ID)
			w.continueChatInTerminal(view, conversation, tab.ID, pane.ID)
		}
	}
	hint := terminalChatRestriction(*pane)
	_, moved := w.paneChatDestination(*pane)
	blocked := w.busy || !moved && (hint != "" || !w.canHandoffChat() || !terminalChatEligible(tab, pane) ||
		conversation.PendingHandoff.ID != "" && conversation.PendingHandoff.Problem == "")
	return "terminal", blocked, hint, func() { w.switchTerminalToChat(session, tab, pane) }
}

func (w *Window) switchTerminalToChat(session *model.Session, tab *model.Tab, pane *model.Pane) {
	if destination, ok := w.paneChatDestination(*pane); ok && len(tab.Panes) == 1 {
		w.showSession(destination.session)
		w.selectTab(destination.tab)
		return
	}
	conversation := w.state.Conversations[pane.ConversationID]
	if (terminalChatEligible(tab, pane) || len(tab.Panes) > 1 && conversation.Owner.Surface == "chat") && (conversation.PendingHandoff.ID == "" || conversation.PendingHandoff.Problem != "") {
		w.requestTerminalChat(session.ID, pane.ID, "", false)
	}
}

func (w *Window) chatTerminalSwitchBlocked(conversation model.Conversation, view *chatView) bool {
	if conversation.Owner.Surface == "terminal" {
		source, _ := w.terminalHandoffSource(conversation)
		return source == nil || conversation.PendingHandoff.ID != "" && conversation.PendingHandoff.Problem == ""
	}
	return conversation.Owner.Surface != "chat" || conversation.Key.NativeID == "" || conversation.PendingHandoff.ID != "" && conversation.PendingHandoff.Problem == "" ||
		view.sending || view.host != nil && (view.host.Working || len(view.host.Pending) > 0)
}

func (w *Window) switchChatToTerminal(tab model.Tab, conversation model.Conversation, view *chatView) {
	if w.chatTerminalSwitchBlocked(conversation, view) {
		return
	}
	if source, pane := w.terminalHandoffSource(conversation); source != nil {
		w.selectConversationEntry(source.ID, conversationTab{tab: *source.TabForPane(pane.ID), pane: pane})
		return
	}
	w.continueChatInTerminal(view, conversation, tab.ID, "")
}

func (w *Window) switchAgentSurface() {
	session := w.state.Session(w.view.session)
	tab := w.currentTab(session)
	if tab == nil {
		return
	}
	if tab.Kind == model.ChatTab {
		if conversation, ok := w.state.Conversations[tab.ConversationID]; ok {
			w.switchChatToTerminal(*tab, conversation, w.chatView(conversation.ID))
		}
		return
	}
	if pane, provider := w.activeTerminalAgent(tab); pane != nil && (provider.ID != "" || pane.ChatOpen) {
		if _, blocked, _, toggle := w.paneSurfaceSwitch(session, tab, pane); !blocked {
			toggle()
		}
	}
}
