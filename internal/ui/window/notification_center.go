package window

import (
	"strconv"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

func (w *Window) notificationButton(c *ui.Context, size float32) {
	unread := len(w.attention.Unread())
	if unread == 0 {
		unread = len(w.screenNotifications())
	}
	label := i18n.Text("sidebar.notificationCenter")
	if unread > 0 {
		label = i18n.Text("sidebar.attentionDescription", "count", unread)
	}
	popupControl(c, func() bool {
		panel := ui.Popover(c).Open(&w.notificationCenterOpen).Trigger("click").
			Placement("bottomRight").NoArrow().NoPadding().Width(notificationWidth.fit(c.Size().W)).
			Content(func() { w.notificationCenter(c) })
		panel.Body(func() {
			ui.Tooltip(c, label, func() {
				ui.Badge(c).Count(unread).Small().Offset(-3, 3).Body(func() {
					ui.IconButton(c, lucide.Bell, label).Size(size, 14)
				})
			}).Disabled(w.notificationCenterOpen)
		})
		return panel.IsOpen()
	})
}

// screenNotifications surfaces inferred states that do not have a daemon
// event, using the first matching pane of each session.
func (w *Window) screenNotifications() []model.AttentionEvent {
	var events []model.AttentionEvent
	for _, session := range w.state.Sessions {
		for _, pane := range session.AllPanes() {
			activity := w.activities[pane.ID]
			if activity != activityInferred && activity != activityApproval && activity != activityAnswer {
				delete(w.readScreenNotifications, pane.ID)
				continue
			}
			if _, recorded := w.attention.Latest[pane.ID]; recorded || w.readScreenNotifications[pane.ID] == activity {
				continue
			}
			event := model.AttentionEvent{SessionID: session.ID, PaneID: pane.ID,
				Reason: model.Inferred, Guessed: true, Unread: true, At: pane.LastActivity, Source: string(pane.BrandAgent())}
			if tab := session.TabForPane(pane.ID); tab != nil {
				event.TabID = tab.ID
			}
			events = append(events, event)
			break
		}
	}
	return events
}

func (w *Window) notificationCenter(c *ui.Context) {
	const padding = 10
	const headerHeight = 28
	unread := len(w.attention.Unread()) != 0
	recorded := w.attention.Notifications()
	screen := w.screenNotifications()
	events := append(recorded, screen...)
	if len(screen) != 0 {
		model.SortAttention(events)
	}
	ui.Column(c, func() {
		ui.Row(c, func() {
			ui.Text(c, i18n.Text("attention.title")).Weight(text.Semibold).Layout(layout.Grow(1))
			available := w.client != nil && !w.busy
			canRead := (len(screen) != 0 || unread) && (!unread || available)
			if ui.Button(c, i18n.Text("attention.readAll")).Text().Small().Disabled(!canRead).Clicked() {
				w.updateNotificationCenter(screen, "attentionReadAll")
			}
			canClear := len(events) != 0 && (len(recorded) == 0 || available)
			if ui.Button(c, i18n.Text("attention.clear")).Text().Small().Disabled(!canClear).Clicked() {
				w.updateNotificationCenter(screen, "attentionClear")
			}
		}, layout.H(headerHeight), layout.Middle(), layout.Gap(4))
		if len(events) == 0 {
			ui.Text(c, i18n.Text("attention.empty")).Secondary()
			return
		}
		ui.Scroll(c, func() {
			for _, event := range events {
				ui.Key(c, event.AttentionKey()+"/"+strconv.FormatUint(event.Sequence, 10), func() {
					w.notificationRow(c, event)
				})
			}
		}, layout.Stretch(), layout.MaxH(panelBodyHeight(c.Size().H, headerHeight+2*padding+4)))
	}, layout.Stretch(), layout.Pad(padding), layout.Gap(4))
}

func (w *Window) markScreenNotificationRead(event model.AttentionEvent) {
	if w.readScreenNotifications == nil {
		w.readScreenNotifications = make(map[string]activityState)
	}
	w.readScreenNotifications[event.PaneID] = w.activities[event.PaneID]
}

func (w *Window) updateNotificationCenter(screen []model.AttentionEvent, op string) {
	for _, event := range screen {
		w.markScreenNotificationRead(event)
	}
	if w.attention.Sequence != 0 {
		w.call(ipc.Control{Op: op, Sequence: w.attention.Sequence}, nil)
	}
}

func (w *Window) notificationRow(c *ui.Context, event model.AttentionEvent) {
	title := event.SummaryFor(i18n.Current())
	if session := w.state.Session(event.SessionID); session != nil {
		title = w.sessionTitle(*session)
		if tab := session.Tab(event.TabID); tab != nil {
			title += " / " + w.tabTitle(*session, *tab)
		}
	}
	if title == "" {
		title = i18n.Text("attention.reason.terminal-notice")
	}
	reason := event.Reason.Label()
	switch {
	case event.Guessed || event.Reason == model.Inferred:
		reason = i18n.Text("attention.screenInferred")
	case event.Reason == model.Failure && event.ExitCode != 0:
		reason = i18n.Text("attention.commandFailed", "code", event.ExitCode)
	}
	row := ui.Div(c, layout.Stretch(), layout.PadVH(6, 7)).Radius(6)
	row.Semantics(a11y.RoleButton, title).A11y(func(node *a11y.Node) { node.Description = reason })
	action := row.Focusable(input.CursorPointer)
	if action.Hovered || action.FocusVisible {
		row.Bg(c.Theme.FillSecondary)
	}
	row.Body(func() {
		ui.Row(c, func() {
			if source, ok := agent.Lookup(agent.ID(event.Source)); ok {
				agentBadge(c, source.ID, 20)
			} else {
				glyphBadge(c, lucide.Terminal, 20)
			}
			ui.Column(c, func() {
				weight := text.Regular
				if event.Unread {
					weight = text.Semibold
				}
				ui.Text(c, title).Weight(weight).NoWrap().Ellipsis().Layout(layout.MinW(0))
				ui.Text(c, reason).Secondary().Size(12).NoWrap().Ellipsis().Layout(layout.MinW(0))
			}, layout.Grow(1), layout.MinW(0), layout.Gap(2))
			if !event.At.IsZero() {
				ui.Text(c, sidebarActivityTime(c.Now().Sub(event.At))).Secondary().Size(11).NoWrap()
			}
		}, layout.Stretch(), layout.Middle(), layout.Gap(8))
	})
	if action.Clicked {
		w.openCenterNotification(event)
	}
}

func (w *Window) openCenterNotification(event model.AttentionEvent) {
	if event.Sequence != 0 && (w.client == nil || w.busy) {
		return
	}
	w.notificationCenterOpen = false
	if w.activeFileGroup() == nil && w.confirmWorkspaceLeave(func() { w.openCenterNotification(event) }) {
		return
	}
	if event.Sequence == 0 {
		w.markScreenNotificationRead(event)
		w.showCenterTarget(event.SessionID, event.TabID, event.PaneID)
		return
	}
	if event.Test && event.SessionID == "" {
		w.call(ipc.Control{Op: "attentionRead", PaneID: event.AttentionKey(), Sequence: event.Sequence}, func(ipc.Result) {
			w.openSettings()
		})
		return
	}
	w.call(ipc.Control{Op: "attentionOpen", SessionID: event.SessionID, TabID: event.TabID, PaneID: event.PaneID, Sequence: event.Sequence},
		func(result ipc.Result) { w.showCenterTarget(result.SessionID, result.TabID, result.PaneID) })
}

func (w *Window) showCenterTarget(session, tab, pane string) {
	if session == "" {
		return
	}
	w.showSession(session)
	w.targetTab, w.targetPane, w.targetNotification = tab, pane, true
	w.applyTarget()
}
