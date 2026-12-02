package window

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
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

func (w *Window) gitMessageControls(c *ui.Context, draft *gitCommitDraft, staged int) {
	g := &draft.generation
	if w.state.Settings.GitCommitAI.Disabled || g.status == "disabled" {
		return
	}
	ui.Row(c, func() {
		if g.cancel != nil {
			if ui.Button(c, gitText("aiStop")).Icon(lucide.Square).Small().Text().Clicked() {
				draft.stopGitMessage()
			}
			return
		}
		label := gitText("aiGenerate")
		button := func() {
			if ui.Button(c, label).Icon(lucide.Sparkles).Small().Text().Disabled(staged == 0 || (g.status != "ready" && g.status != "failed")).Clicked() {
				w.startGitMessage(draft)
			}
		}
		switch g.status {
		case "sign-in", "no-provider", "unsupported", "unavailable", "checking", "failed":
			ui.Tooltip(c, gitText("ai."+g.status, "detail", g.detail), button)
		default:
			button()
		}
	}, layout.Shrink(0), layout.Middle(), layout.Gap(4))
	if g.truncated {
		ui.Text(c, gitText("aiTruncated")).Size(c.Theme.FontSizeSM).Secondary().Ellipsis().Layout(layout.MinW(0))
	}
	if g.status == "sign-in" || g.status == "no-provider" || g.status == "unsupported" ||
		g.status == "unavailable" || g.status == "failed" {
		ui.Text(c, gitText("ai."+g.status, "detail", g.detail)).Size(c.Theme.FontSizeSM).Secondary().Ellipsis().Layout(layout.MinW(0))
	}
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
			menu := dismissibleDropdown(c, ui.Dropdown(c, items), func() {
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
