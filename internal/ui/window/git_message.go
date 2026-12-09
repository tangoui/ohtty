package window

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

type gitMessageDraft struct {
	cancel                context.CancelFunc
	serial                uint64
	token, status, detail string
	truncated, received   bool
}

func (d *gitCommitDraft) applyGitMessage(serial uint64, event ipc.GitMessageEvent) {
	generation := &d.generation
	if serial != generation.serial || generation.token != "" && event.Token != generation.token {
		return
	}
	generation.token, generation.status, generation.detail = event.Token, event.Status, event.Detail
	generation.truncated = event.Truncated
	if event.Text != "" && event.Status == "streaming" {
		if !generation.received {
			d.message = ""
			generation.received = true
		}
		d.message += event.Text
	}
}

func (d *gitCommitDraft) stopGitMessage() {
	g := &d.generation
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
		g.serial++
		if g.status == "streaming" {
			g.status = "ready"
		}
	}
}

func (w *Window) checkGitMessageStatus() {
	conn := w.client
	if conn == nil || w.ctx == nil || conn.Welcome.Capabilities&ipc.GitWriteV1 == 0 {
		return
	}
	key := w.gitRepoKey()
	draft := w.gitDraft()
	g := &draft.generation
	if g.cancel != nil {
		return
	}
	g.status = "checking"
	g.serial++
	serial := g.serial
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 15*time.Second)
		defer cancel()
		var result ipc.Result
		err := conn.Call(ctx, ipc.Control{Op: "gitMessageStatus"}, &result)
		w.post(func() {
			if w.client != conn || w.gitRepoKey() != key || serial != g.serial {
				return
			}
			if err != nil || result.GitMessage == nil {
				g.status, g.detail = "unavailable", ""
				return
			}
			g.status, g.detail = result.GitMessage.Status, result.GitMessage.Detail
		})
	}()
}

func (w *Window) startGitMessage(draft *gitCommitDraft) {
	conn := w.client
	v := &w.inspection
	session, tab, root := v.session, v.tab, v.git.root.Path
	ctx, cancel := context.WithTimeout(w.ctx, 92*time.Second)
	g := &draft.generation
	g.serial++
	serial := g.serial
	g.cancel, g.token, g.status, g.detail = cancel, "", "streaming", ""
	g.truncated, g.received = false, false
	match := func() bool {
		return w.client == conn && v.session == session && v.tab == tab && v.git.root.Path == root && g.serial == serial
	}
	go func() {
		defer cancel()
		scope := ipc.Control{SessionID: session, TabID: tab, Inspect: ipc.InspectionRequest{Root: root}}
		err := conn.GenerateGitMessage(ctx, scope, func(event ipc.GitMessageEvent) {
			w.post(func() {
				if match() {
					draft.applyGitMessage(serial, event)
				}
			})
		})
		w.post(func() {
			if match() {
				g.cancel = nil
				if err != nil {
					g.status, g.detail = "failed", err.Error()
				} else if g.status == "complete" || g.status == "stopped" {
					g.status, g.detail = "ready", ""
				}
			}
		})
	}()
}

// gitMessageAvailable reports whether AI commit messages are offered.
func (w *Window) gitMessageAvailable(draft *gitCommitDraft) bool {
	return !w.state.Settings.GitCommitAI.Disabled && draft.generation.status != "disabled"
}

// gitMessageButton draws the generate (or stop) button that shares a row
// with the amend checkbox.
func (w *Window) gitMessageButton(c *ui.Context, draft *gitCommitDraft, staged int) {
	g := &draft.generation
	if !w.gitMessageAvailable(draft) {
		return
	}
	if g.cancel != nil {
		if ui.Button(c, gitText("aiStop")).Icon(lucide.Square).Small().Text().Layout(layout.Shrink(0)).Clicked() {
			draft.stopGitMessage()
		}
	} else {
		retry := g.status == "ready" || g.status == "failed" || g.status == "sign-in"
		if ui.Button(c, gitText("aiGenerate")).Icon(lucide.Sparkles).Small().Text().
			Layout(layout.Shrink(0)).Disabled(staged == 0 || !retry).Clicked() {
			w.startGitMessage(draft)
		}
	}
}

// gitMessageNotices draws the generation notices below the controls row.
func (w *Window) gitMessageNotices(c *ui.Context, draft *gitCommitDraft) {
	g := &draft.generation
	if !w.gitMessageAvailable(draft) {
		return
	}
	if g.truncated {
		gitMessageNotice(c, gitText("aiTruncated"), false)
	}
	switch g.status {
	case "sign-in":
		command := "codex login"
		if g.detail == "claude" {
			command = "claude auth login"
		}
		gitMessageNotice(c, gitText("ai.sign-in", "command", command), true)
	case "failed":
		gitMessageNotice(c, gitText("ai.failed", "detail", g.detail), true)
	case "no-provider", "unsupported", "unavailable":
		gitMessageNotice(c, gitText("ai."+g.status), false)
	}
}

func gitMessageNotice(c *ui.Context, message string, warn bool) {
	colour, icon := c.Theme.TextSecondary, lucide.Info
	if warn {
		colour, icon = c.Theme.Warning.Text, lucide.TriangleAlert
	}
	ui.Row(c, func() {
		ui.Icon(c, icon).Size(14).Color(colour)
		ui.Text(c, message).Size(c.Theme.FontSizeSM).Color(colour).
			Layout(layout.Grow(1), layout.MinW(0))
	}, layout.Gap(5), layout.PadVH(0, 5), layout.Shrink(0), layout.MinW(0))
}

func (w *Window) gitCommitAISettings(c *ui.Context) {
	settings := w.gitCommitAI
	settingsGroup(c, gitText("aiSettings"), func() {
		settingsRow(c, gitText("aiGenerate"), gitText("aiHelp"), func() {
			enabled := !settings.Disabled
			if ui.Switch(c, &enabled).A11yLabel(gitText("aiGenerate")).Changed() {
				settings.Disabled = !enabled
			}
		})
		settingsRow(c, gitText("aiProvider"), "", func() {
			items := []ui.MenuItem{
				{Key: "default", Label: gitText("aiDefault")},
				{Key: "claude", Label: "Claude Code"},
				{Key: "codex", Label: "Codex"},
			}
			label := gitText("aiDefault")
			if provider, ok := agent.Lookup(settings.Provider); ok {
				label = provider.Name
			}
			menu := dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick), func() {
				ui.Button(c, label).Small().A11yLabel(gitText("aiProvider"))
			})
			if key := menu.Clicked(); key != "" {
				settings.Provider = agent.ID(key)
				if key == "default" {
					settings.Provider = ""
				}
			}
		})
	})
	w.gitCommitAI = settings
}
