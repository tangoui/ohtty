package window

import (
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type aiWorkspaceState struct {
	snapshot  ipc.AIWorkspace
	instance  string
	requested time.Time
	focus     uint64
}

func (w *Window) pollAIWorkspace() {
	remote := w.client
	if remote == nil || remote.Welcome.Capabilities&ipc.AIControlV1 == 0 {
		w.aiWorkspace = aiWorkspaceState{}
		return
	}
	if w.aiWorkspace.instance != remote.Welcome.Instance {
		w.aiWorkspace = aiWorkspaceState{instance: remote.Welcome.Instance}
	}
	if time.Since(w.aiWorkspace.requested) < time.Second {
		return
	}
	w.aiWorkspace.requested = time.Now()
	w.callAISettings(ipc.Control{Op: "aiWorkspace", Active: w.settingsOpen && w.settingsSection == aiControlSection}, func(result ipc.Result, err error) {
		if err != nil || result.AIWorkspace == nil {
			return
		}
		snapshot := *result.AIWorkspace
		if w.aiWorkspace.focus == 0 && w.aiWorkspace.snapshot.Focus.Sequence == 0 && snapshot.Focus.Sequence != 0 && !w.state.Settings.AIControl {
			w.aiWorkspace.focus = snapshot.Focus.Sequence
		}
		w.aiWorkspace.snapshot = snapshot
		if snapshot.Focus.Sequence > w.aiWorkspace.focus {
			w.aiWorkspace.focus = snapshot.Focus.Sequence
			if w.manager.active == w {
				w.locateAIRequest(snapshot.Focus.Session, snapshot.Focus.Tab, snapshot.Focus.Pane)
			}
		}
	})
	time.AfterFunc(time.Second, func() {
		if w.ctx.Err() == nil {
			w.post(w.invalidate)
		}
	})
}

func (w *Window) aiActivity(pane, session string) (ipc.AIActivity, bool) {
	for _, activity := range w.aiWorkspace.snapshot.Activity {
		if (pane != "" && activity.Pane == pane || pane == "" && activity.Session == session) &&
			(activity.Until.IsZero() || time.Now().Before(activity.Until)) {
			return activity, true
		}
	}
	return ipc.AIActivity{}, false
}

func aiActivityColor(dark bool) theme.Color {
	if dark {
		return theme.Hex("#60a5fa")
	}
	return theme.Hex("#2563eb")
}

func (w *Window) locateAIRequest(session, tab, pane string) {
	if session == "" {
		return
	}
	w.manager.OpenTarget(session, tab, pane, false, "", false, true)
}

type aiApprovalAction struct {
	key, label string
}

func aiApprovalActions(card ipc.AIApproval) []aiApprovalAction {
	actions := []aiApprovalAction{{"deny", "aiControl.deny"}, {"once", "aiControl.once"}}
	if card.SessionGrant {
		actions = append(actions, aiApprovalAction{"session", "aiControl.allowSession"})
	}
	return actions
}

func (w *Window) aiApprovalCard(c *ui.Context) {
	cards := w.aiWorkspace.snapshot.Approvals
	if !w.state.Settings.AIControl || len(cards) == 0 {
		return
	}
	card := cards[0]
	if time.Now().After(card.Expires) || w.manager.active != w {
		return
	}
	ui.Key(c, card.ID, func() {
		ui.Column(c, func() {
			ui.Text(c, i18n.Text("aiControl.request")).Weight(text.Semibold)
			ui.Text(c, i18n.Text("aiControl.action", "source", aiClientName(card.Source), "tool", card.Tool)).
				Layout(layout.MinW(0))
			if card.Target != "" {
				ui.Text(c, card.Target).Secondary().NoWrap().Ellipsis()
			}
			if card.Detail != "" {
				ui.Text(c, card.Detail).Layout(layout.MaxW(350), layout.MinW(0))
			}
			if card.Directory != "" {
				ui.Text(c, card.Directory).Secondary().NoWrap().Ellipsis()
			}
			if card.ProductionHost != "" {
				ui.Text(c, i18n.Text("aiControl.production", "host", card.ProductionHost)).Color(c.Theme.Error.Text)
			}
			if card.Session != "" && ui.Button(c, i18n.Text("aiControl.locate")).Small().Clicked() {
				w.locateAIRequest(card.Session, card.Tab, card.Pane)
			}
			ui.Row(c, func() {
				for _, action := range aiApprovalActions(card) {
					button := ui.Button(c, i18n.Text(action.label)).Small()
					if action.key == "once" {
						button.Primary()
					}
					if button.Clicked() {
						w.sendAIAdmin(ipc.AIAdmin{Request: card.ID, Decision: action.key})
						w.aiWorkspace.snapshot.Approvals = slices.DeleteFunc(cards, func(current ipc.AIApproval) bool { return current.ID == card.ID })
					}
				}
			}, layout.Gap(6))
		}, layout.Abs(layout.Unset, layout.Unset, 16, 16), layout.W(380), layout.Pad(14), layout.Gap(8)).
			Bg(c.Theme.BgContainer).Border(1, aiActivityColor(c.Theme.Dark)).Radius(9)
	})
}

func (w *Window) sendAIAdmin(admin ipc.AIAdmin) {
	w.callAISettings(ipc.Control{Op: "aiAdmin", AIAdmin: &admin}, func(result ipc.Result, err error) {
		if err != nil {
			w.pendingProblem = err.Error()
			return
		}
		if result.State != nil {
			w.update(*result.State)
		}
		w.aiWorkspace.requested = time.Time{}
		w.aiSettings.lastRefresh = time.Time{}
	})
}

func (w *Window) aiInspectionPane(c *ui.Context, pane model.Pane) {
	session := w.state.Session(w.view.session)
	owner := session.TabForPane(pane.ID)
	if owner == nil {
		return
	}
	kind := pane.ViewKind
	if kind == model.FilesTab && owner.HostID != "" {
		kind = model.SFTPTab
	}
	if w.aiInspectionViews == nil {
		w.aiInspectionViews = make(map[string]*Window)
	}
	split := w.aiInspectionViews[pane.ID]
	if split == nil {
		split = &Window{manager: w.manager, runner: w.runner, surface: w.surface, ctx: w.ctx, home: w.home}
		w.aiInspectionViews[pane.ID] = split
	}
	split.client, split.state = w.client, w.state
	split.view.session, split.view.tab, split.view.pane = session.ID, owner.ID, pane.ID
	split.aiInspectionTab = &model.Tab{ID: owner.ID, Kind: kind, HostID: owner.HostID, Directory: pane.CurrentDir}
	split.syncInspection(session, split.aiInspectionTab)
	ui.Column(c, func() {
		ui.Row(c, func() {
			ui.Text(c, i18n.Text("aiControl.view."+string(pane.ViewKind))).Weight(text.Semibold).Layout(layout.Grow(1))
			w.terminalPaneTools(c, pane.ID, true, layout.Gap(1))
		}, layout.Middle(), layout.PadVH(3, 8))
		switch kind {
		case model.FilesTab:
			split.filePage(c, session)
		case model.SFTPTab:
			split.remoteFilesPage(c)
		case model.GitTab:
			split.gitPage(c)
		}
		if split.pendingProblem != "" {
			ui.Text(c, split.pendingProblem).Color(c.Theme.Error.Text)
			split.pendingProblem = ""
		}
	}, layout.Fill(), layout.MinW(0), layout.MinH(0)).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(7).Clip()
}
