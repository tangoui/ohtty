package window

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohssh/internal/hookconfig"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) openSettings() {
	w.settingsOpen = true
	w.notificationSettings = w.state.Clone().Settings.Notifications
	w.defaultDir = w.state.Settings.DefaultDir
	w.startAtLogin = w.state.Settings.StartAtLogin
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
				w.settingsError = "没有需要更改的配置"
				return
			}
			w.hookChanges, w.hookDiff, w.hookPreview = changes, diff.String(), true
			w.hookRisk = hookconfig.HasNotifyChain(changes)
		})
	}()
}

func (w *Window) hookPreviewDialog(c *ui.Context) {
	preview := ui.Modal(c, &w.hookPreview, "确认钩子配置变更").Width(780).OkText("确认写入").CancelText("取消")
	preview.Body(func() {
		ui.Column(c, func() {
			if w.hookRisk {
				ui.Text(c, "Codex 将通过 ohssh 转发给现有通知命令。移动或移除 ohssh 后，原命令也会收不到通知。").Color(c.Theme.Warning.Text)
			}
			ui.Scroll(c, func() { ui.Text(c, w.hookDiff) }, layout.H(340), layout.Fill())
		}, layout.Gap(8))
	})
	if preview.Ok() {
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
					w.settingsError = "钩子配置已更新"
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
				lines = append(lines, "Codex 的 notify 已被其他设置改写。")
			}
			if health.Target == "" {
				lines = append(lines, "未找到 ohssh 的 Codex 通知入口。")
			} else if health.TargetExecutable {
				lines = append(lines, "ohssh 通知入口可执行。")
			} else {
				lines = append(lines, "ohssh 通知入口缺失或不可执行："+health.Target)
			}
			if health.Chain {
				if health.OriginalExecutable {
					lines = append(lines, "原通知命令可执行。")
				} else {
					lines = append(lines, "原通知命令缺失或不可执行："+health.Original)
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
			state.label += "（推测）"
			state.tag = "purple"
		}
		state.priority = e.Reason.Priority()
		state.attention = e.Unread
		return state
	}
	return paneAppearance(pane, w.activities[pane.ID])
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
