package window

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohssh/internal/hookconfig"
	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) openSettings() {
	w.settingsOpen = true
	w.notificationSettings = w.state.Clone().Settings.Notifications
	w.defaultDir = w.state.Settings.DefaultDir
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

func (w *Window) settingsPage(c *ui.Context) {
	settings := &w.notificationSettings
	modal := ui.Modal(c, &w.settingsOpen, "提醒设置").Width(620).OkText("保存").CancelText("取消")
	modal.Body(func() {
		ui.Column(c, func() {
			ui.Input(c, &w.defaultDir).A11yLabel("新建会话的默认目录").Placeholder("新建会话的默认目录").Layout(layout.Fill()).Changed()
			enabled, sound := !settings.Disabled, !settings.Silent
			if ui.Checkbox(c, "系统通知", &enabled).Changed() {
				settings.Disabled = !enabled
			}
			if ui.Checkbox(c, "通知声音", &sound).Changed() {
				settings.Silent = !sound
			}
			ui.Text(c, "通知原因").Strong()
			ui.Row(c, func() {
				for _, r := range []model.Reason{model.Approval, model.Answer, model.Inferred, model.Failure, model.Done} {
					on := !settings.DisabledReasons[r]
					if ui.Checkbox(c, r.Label(), &on).Changed() {
						if settings.DisabledReasons == nil {
							settings.DisabledReasons = make(map[model.Reason]bool)
						}
						settings.DisabledReasons[r] = !on
					}
				}
			}, layout.Gap(8), layout.WrapItems())
			for _, session := range w.state.Sessions {
				muted := settings.MutedSessions[session.ID]
				if ui.Checkbox(c, "静音 · "+session.Name, &muted).Changed() {
					if settings.MutedSessions == nil {
						settings.MutedSessions = make(map[string]bool)
					}
					settings.MutedSessions[session.ID] = muted
				}
			}
			ui.Row(c, func() {
				durationInput(c, "成功命令（秒）", &settings.CompletionSeconds, 10)
				durationInput(c, "失败命令（秒）", &settings.FailureSeconds, 3)
				durationInput(c, "Codex 静止（秒）", &settings.IdleSeconds, 3)
			}, layout.Gap(12))
			patterns := strings.Join(settings.ApprovalPatterns, " | ")
			if ui.Input(c, &patterns).A11yLabel("Codex 审批匹配").Placeholder("Codex 审批提示，可用 | 分隔").Layout(layout.Fill()).Changed() {
				settings.ApprovalPatterns = nil
				for _, part := range strings.Split(patterns, "|") {
					if part = strings.TrimSpace(part); part != "" {
						settings.ApprovalPatterns = append(settings.ApprovalPatterns, part)
					}
				}
			}
			ui.Row(c, func() {
				if ui.Button(c, "预览安装钩子").Clicked() {
					w.previewHooks(false)
				}
				if ui.Button(c, "预览撤销钩子").Clicked() {
					w.previewHooks(true)
				}
				if ui.Button(c, "检查钩子健康").Clicked() {
					w.checkHookHealth()
				}
				if ui.Button(c, "开启系统通知权限").Disabled(w.manager == nil || w.manager.requestPermission == nil).Clicked() {
					go w.manager.requestPermission()
				}
			}, layout.Gap(8), layout.WrapItems())
			ui.Text(c, "Codex 安装后，在 Codex /hooks 中审查并信任 ohssh 命令。").Secondary()
			if w.settingsError != "" {
				ui.Text(c, w.settingsError).Secondary()
			}
		}, layout.Gap(9))
	})
	if modal.Ok() {
		next := w.state.Settings
		next.DefaultDir = strings.TrimSpace(w.defaultDir)
		next.Notifications = *settings
		w.call(ipc.Control{Op: "settings", Settings: next}, func(ipc.Result) { w.settingsOpen = false })
	}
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
		state.priority = e.Reason.Priority()
		state.attention = e.Unread
		return state
	}
	return paneAppearance(pane, w.activities[pane.ID])
}

func (w *Window) attentionTime(s model.Session) uint64 {
	var sequence uint64
	for _, p := range s.Panes {
		e := w.attention.Latest[p.ID]
		if e.Unread {
			sequence = max(sequence, e.Sequence)
		}
	}
	return sequence
}
