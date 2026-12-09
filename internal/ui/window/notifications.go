package window

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/hookconfig"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

func (w *Window) openSettings() {
	w.notificationCenterOpen = false
	w.settingsOpen = true
	w.notificationSettings = w.state.Clone().Settings.Notifications
	w.agentHookMode = w.state.Settings.HookMode()
	w.defaultDir = w.state.Settings.DefaultDir
	w.startAtLogin = w.state.Settings.StartAtLogin
	w.gitCommitAI = w.state.Settings.GitCommitAI
	w.filesAIMarks = w.state.Settings.FileAIMarksEnabled()
	w.newTabAction = w.state.Settings.NewTabBehavior()
	w.saveTerminalHistory = !w.state.Settings.DisableHistory
	w.restoreCommands = w.state.Settings.RestoreCommands
	w.restoreExclusions = strings.Join(w.state.Settings.ExcludeRestore, ", ")
	w.terminalHistoryMessage = ""
	w.settingsLastEdit = w.state.Clone().Settings
	w.settingsError = ""
	w.invalidate()
}

func (w *Window) hookConfig() (hookconfig.Config, error) {
	exe, err := os.Executable()
	if err != nil {
		return hookconfig.Config{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return hookconfig.Config{}, err
	}
	isolated := w.manager.profile.Scope != ""
	if isolated {
		home = filepath.Join(w.manager.profile.Root, "hook-home")
	}
	return hookconfig.Config{Executable: exe, Home: home, Root: w.manager.profile.Root, Isolated: isolated}, nil
}

func (w *Window) previewHooks(id string, undo bool) {
	config, err := w.hookConfig()
	if err != nil {
		w.settingsError = err.Error()
		return
	}
	w.hookPage.editing = true
	w.hookPage.updated = false
	w.settingsError = ""
	go func() {
		changes, err := config.PreviewAgentChange(id, undo)
		preview := newConfigPreview(changes, config.Home, config.BackupDir())
		w.post(func() {
			w.hookPage.editing = false
			if err != nil {
				w.settingsError = err.Error()
				return
			}
			if len(changes) == 0 {
				w.settingsError = i18n.Text("hooks.noChanges")
				return
			}
			w.hookPage.agent, w.hookPage.undo = id, undo
			w.hookChanges, w.hookPreview, w.hookConfigPreview = changes, true, preview
			w.hookApplyError = ""
			w.hookRisk = hookconfig.HasNotifyChain(changes)
		})
	}()
}

func (w *Window) hookPreviewDialog(c *ui.Context) {
	if !w.hookPreview {
		w.hookConfigPreview.close()
		w.hookChanges = nil
		return
	}
	page := &w.hookPage
	dialog := adaptiveModal(c, &w.hookPreview, i18n.Text("hooks.preview"), detailWidth).
		OkText(i18n.Text("hooks.apply")).CancelText(i18n.Text("hooks.cancel")).
		ConfirmLoading(page.editing).MaskClosable(!page.editing).Keyboard(!page.editing)
	backupKey := "hooks.previewBackup"
	if page.undo {
		backupKey = "hooks.previewRemoveBackup"
		dialog.OkText(i18n.Text("hooks.remove")).Danger()
	}
	scrollModalBody(c, dialog, true, func() {
		ui.Column(c, func() {
			var paths []string
			for _, file := range w.hookConfigPreview.files {
				paths = append(paths, file.path)
			}
			var path string
			if len(paths) == 1 {
				path = w.hookConfigPreview.files[0].change.Path
			}
			id := agent.ID(page.agent)
			configPreviewSummary(c, id, hookPreviewSummary(i18n.Current(), id, page.undo, paths), path)
			if w.hookRisk {
				ui.Text(c, i18n.Text("hooks.forwardingWarning")).Color(c.Theme.Warning.Text)
			}
			w.hookConfigPreview.body(c, backupKey)
			if w.hookApplyError != "" {
				ui.Text(c, w.hookApplyError).Color(c.Theme.Error.Text)
			}
		}, layout.Stretch(), layout.Gap(10))
	})
	if page.editing {
		w.hookPreview = true
		return
	}
	if !dialog.Ok() || dialog.Cancelled() || w.manager == nil {
		return
	}
	w.hookPreview = true
	config, err := w.hookConfig()
	if err != nil {
		w.hookApplyError = i18n.ErrorText(i18n.Current(), err)
		return
	}
	changes, id, undo := w.hookChanges, page.agent, page.undo
	page.editing = true
	w.hookApplyError = ""
	go func() {
		err := config.ApplyAgentChange(id, changes, undo)
		status := config.AgentStatus(id)
		w.post(func() {
			if page.status == nil {
				page.status = make(map[agent.ID]hookconfig.AgentHookStatus)
			}
			page.status[agent.ID(id)] = status
			page.editing = false
			if err != nil {
				w.hookApplyError = i18n.ErrorText(i18n.Current(), err)
			} else {
				w.hookPreview = false
				page.updated = true
				w.checkAllHooks()
			}
		})
	}()
}

func durationInput(c *ui.Context, label string, dst *int, fallback int) {
	value := float64(*dst)
	if value == 0 {
		value = float64(fallback)
	}
	ui.Column(c, func() {
		ui.Text(c, label).Secondary()
		if ui.InputNumber(c, &value).Min(1).Max(3600).Width(110).Changed() {
			*dst = int(value)
		}
	}, layout.Gap(4))
}

func (w *Window) appearance(pane model.Pane) statusAppearance {
	e, ok := w.attention.Latest[pane.ID]
	if pane.Working && pane.Status == model.Running &&
		(!ok || !e.Unread && e.Reason != model.Approval && e.Reason != model.Answer && e.Reason != model.Inferred) {
		return workingAppearance()
	}
	if ok {
		state := paneAppearance(pane, map[model.Reason]activityState{model.Approval: activityApproval, model.Answer: activityAnswer, model.Inferred: activityInferred, model.Done: activityDone}[e.Reason])
		if e.Reason == model.Failure {
			state = paneAppearance(model.Pane{Status: model.Exited, ExitCode: e.ExitCode}, 0)
		}
		if e.Reason == model.TerminalNotice {
			state = statusAppearance{label: e.Reason.Label(), tag: "default"}
		}
		if e.Guessed && e.Reason != model.Inferred {
			state.label = i18n.Text("hooks.inferredStatus", "status", state.label)
			state.tag = "purple"
		}
		state.priority = e.Reason.Priority()
		state.attention = e.Unread
		return state
	}
	activity := w.activities[pane.ID]
	if activity == 0 && pane.Command.Kind == model.Shell && pane.Status == model.Running && pane.Foreground == "" {
		activity = activityIdle
	}
	return paneAppearance(pane, activity)
}

func (w *Window) attentionTime(s model.Session) uint64 {
	var sequence uint64
	if event := w.attention.Latest[model.HookTestKey(s.ID)]; event.Unread {
		sequence = event.Sequence
	}
	for _, p := range s.AllPanes() {
		e := w.attention.Latest[p.ID]
		if e.Unread {
			sequence = max(sequence, e.Sequence)
		}
	}
	return sequence
}

func (w *Window) codexHookTrustDialog(c *ui.Context) {
	dialog := adaptiveModal(c, &w.codexHookPreviewOpen, i18n.Text("hooks.trustCodex"), detailWidth).OkText(i18n.Text("hooks.trustAndEnable")).CancelText(i18n.Text("hooks.cancel"))
	scrollModalBody(c, dialog, true, func() {
		ui.Column(c, func() {
			hooks := w.codexHookPreview.CodexHooks
			configPreviewSummary(c, "codex", i18n.N(i18n.Current(), "hooks.trustPreviewSummary", len(hooks)), "")
			for _, hook := range hooks {
				ui.Column(c, func() {
					ui.Text(c, hook.Event).Weight(text.Semibold)
					ui.Text(c, hook.Command).Size(12).Layout(layout.MinW(0))
					ui.Text(c, i18n.Text("hooks.trustPreviewHash", "hash", hook.Hash)).Size(12).Secondary().Layout(layout.MinW(0))
				}, layout.Stretch(), layout.Pad(10), layout.Gap(5)).
					Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(8)
			}
		}, layout.Stretch(), layout.Gap(10))
	})
	if dialog.Ok() && len(w.codexHookPreview.CodexHooks) > 0 {
		w.codexHookPreviewOpen = false
		w.call(ipc.Control{Op: "codexHookTrust", Dir: w.defaultDirectory(), Name: w.codexHookPreview.CodexHookConsent}, nil)
	}
}
