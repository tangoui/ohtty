package window

import (
	"strconv"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	permissionui "github.com/tangoui/ohtty/internal/ui/platform/permissions"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

func sameAttentionFallback(previous, event model.AttentionEvent) bool {
	return previous.Sequence == event.Sequence && previous.NotificationFallback
}

func (w *Window) newAttentionToast(previous, next model.Attention) model.AttentionEvent {
	if !w.inputFocused {
		return model.AttentionEvent{}
	}
	var newest model.AttentionEvent
	for key, event := range next.Latest {
		if event.Unread && event.NotificationFallback && event.Sequence > newest.Sequence &&
			!sameAttentionFallback(previous.Latest[key], event) &&
			(w.view.session != event.SessionID || w.view.tab != event.TabID) {
			newest = event
		}
	}
	return newest
}

// attentionBadge counts the unread alerts for the dock icon or taskbar
// button.
func (w *Window) attentionBadge() string {
	count := len(w.attention.Unread())
	if count == 0 {
		return ""
	}
	return strconv.Itoa(count)
}

func (m *Manager) updateAttentionBadge() {
	badge := ""
	if m.active != nil {
		badge = m.active.attentionBadge()
	}
	if badge != m.attentionBadge {
		m.attentionBadge = badge
		_ = appctl.SetBadge(m.app, badge)
	}
}

func (w *Window) renderAttentionToast(c *ui.Context) {
	event := w.attentionToast
	if event.Sequence == 0 {
		return
	}
	w.attentionToast = model.AttentionEvent{}
	latest := w.attention.Latest[event.AttentionKey()]
	session := w.state.Session(event.SessionID)
	if !w.inputFocused || !latest.Unread || latest.Sequence != event.Sequence || session == nil ||
		(w.view.session == event.SessionID && w.view.tab == event.TabID) {
		return
	}
	language := i18n.Current()
	ui.Notification(c, "info", session.Name+" · "+event.Reason.LabelFor(language)).
		Description(event.SummaryFor(language)).Placement(ui.NotifyBottomEnd).Duration(6 * time.Second).Key("agent-attention").
		OnClick(func() {
			w.manager.OpenTarget(event.SessionID, event.TabID, event.PaneID, false, "", false, true)
		})
}

func (w *Window) notificationPermissionHint(c *ui.Context) {
	if w.manager == nil || w.manager.sidebar.NotificationHintDismissed || w.permissions.status == nil ||
		w.permissions.status.Notification != permissions.Denied {
		return
	}
	ui.Row(c, func() {
		ui.Text(c, i18n.Text("settings.notifications.permissionDenied")).Color(c.Theme.Warning.Text)
		ui.Row(c, func() {}, layout.Grow(1))
		if ui.Button(c, i18n.Text("settings.notifications.openSystemSettings")).Text().Small().Clicked() {
			w.openPermissionPanel(permissionui.Notifications)
		}
		if ui.IconButton(c, lucide.X, i18n.Text("settings.notifications.dismissPermissionHint")).Size(24, 14).Clicked() {
			w.manager.sidebar.NotificationHintDismissed = true
			w.manager.scheduleSidebarWrite()
			for _, win := range w.manager.windows {
				win.invalidate()
			}
		}
	}, layout.Stretch(), layout.Middle(), layout.Gap(6), layout.PadVH(3, 10),
		layout.Margin(geom.Insets{Left: 2, Right: 8, Bottom: 6})).Bg(c.Theme.Warning.Bg).Radius(7)
}
