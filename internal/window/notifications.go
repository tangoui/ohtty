package window

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/hookconfig"
	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) openSettings() {
	w.settingsOpen = true
	w.notificationSettings = w.state.Clone().Settings.Notifications
	w.agentHookMode = w.state.Settings.HookMode()
	w.defaultDir = w.state.Settings.DefaultDir
	w.startAtLogin = w.state.Settings.StartAtLogin
	w.gitCommitAI = w.state.Settings.GitCommitAI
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
	if w.manager.profile.Scope != "" {
		home = filepath.Join(w.manager.profile.Root, "hook-home")
	}
	return hookconfig.Config{Executable: exe, Home: home, Root: w.manager.profile.Root}, nil
}

func (w *Window) previewHooks(undo bool) {
	config, err := w.hookConfig()
	if err != nil {
		w.settingsError = err.Error()
		return
	}
	go func() {
		changes, err := config.Preview(undo)
		var diff strings.Builder
		for _, change := range changes {
			diff.WriteString(change.Diff(2))
		}
		w.post(func() {
			if err != nil {
				w.settingsError = err.Error()
				return
			}
			if len(changes) == 0 {
				w.settingsError = i18n.Text("hooks.noChanges")
				return
			}
			w.hookChanges, w.hookDiff, w.hookPreview = changes, diff.String(), true
			w.hookPreviewDismiss = draftDismiss{}
			w.hookRisk = hookconfig.HasNotifyChain(changes)
		})
	}()
}

func (w *Window) hookPreviewDialog(c *ui.Context) {
	preview := adaptiveModal(c, &w.hookPreview, i18n.Text("hooks.preview"), detailWidth).OkText(i18n.Text("hooks.done")).CancelText(i18n.Text("hooks.cancel"))
	canApply := w.manager != nil && w.manager.profile.Scope != ""
	if canApply {
		preview.OkText(i18n.Text("hooks.apply"))
	}
	scrollModalBody(c, preview, true, func() {
		ui.Column(c, func() {
			if w.hookRisk {
				ui.Text(c, i18n.Text("hooks.forwardingWarning")).Color(c.Theme.Warning.Text)
			}
			ui.Text(c, w.hookDiff)
		}, layout.Gap(8))
	})
	w.hookPreviewDismiss.finish(c, &w.hookPreview, preview.Cancelled(), canApply && len(w.hookChanges) > 0)
	if preview.Ok() && !preview.Cancelled() {
		w.hookPreview = false
		if !canApply {
			return
		}
		config, err := w.hookConfig()
		if err != nil {
			w.settingsError = err.Error()
			return
		}
		changes := w.hookChanges
		w.hookPreview = false
		go func() {
			err := config.Apply(changes)
			w.post(func() {
				if err != nil {
					w.settingsError = err.Error()
				} else {
					w.settingsError = i18n.Text("hooks.updated")
				}
			})
		}()
	}
}

func (w *Window) checkHookHealth() {
	config, err := w.hookConfig()
	if err != nil {
		w.settingsError = err.Error()
		return
	}
	go func() {
		health, err := config.Health()
		w.post(func() {
			if err != nil {
				w.settingsError = err.Error()
				return
			}
			var lines []string
			if health.Rewritten {
				lines = append(lines, i18n.Text("hooks.notifyRewritten"))
			}
			if health.Target == "" {
				lines = append(lines, i18n.Text("hooks.missingTarget"))
			} else if health.TargetExecutable {
				lines = append(lines, i18n.Text("hooks.targetExecutable"))
			} else {
				lines = append(lines, i18n.Text("hooks.targetNotExecutable", "path", health.Target))
			}
			if health.Chain {
				if health.OriginalExecutable {
					lines = append(lines, i18n.Text("hooks.originalExecutable"))
				} else {
					lines = append(lines, i18n.Text("hooks.originalNotExecutable", "path", health.Original))
				}
			}
			w.settingsError = strings.Join(lines, "\n")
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
	if e, ok := w.attention.Latest[pane.ID]; ok {
		state := paneAppearance(pane, map[model.Reason]activityState{model.Approval: activityApproval, model.Answer: activityAnswer, model.Inferred: activityInferred, model.Done: activityDone}[e.Reason])
		if e.Reason == model.Failure {
			state = paneAppearance(model.Pane{Status: model.Exited, ExitCode: e.ExitCode}, 0)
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
			for _, hook := range w.codexHookPreview.CodexHooks {
				ui.Text(c, hook.Event)
				ui.Text(c, hook.Command).Secondary()
				ui.Text(c, hook.Hash).Secondary()
			}
		}, layout.Gap(5))
	})
	if dialog.Ok() && len(w.codexHookPreview.CodexHooks) > 0 {
		w.codexHookPreviewOpen = false
		w.call(ipc.Control{Op: "codexHookTrust", Dir: w.defaultDirectory(), Name: w.codexHookPreview.CodexHookConsent}, nil)
	}
}
