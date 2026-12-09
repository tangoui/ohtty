package window

import (
	"strings"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

type gitCommitDraft struct {
	generation         gitMessageDraft
	message, previous  string
	hook, expectedHead string
	amend, focused     bool
}

func gitCommitSubjectLong(message string) bool {
	subject, _, _ := strings.Cut(message, "\n")
	return utf8.RuneCountInString(strings.TrimSuffix(subject, "\r")) > 72
}

func (d *gitCommitDraft) intent(head string, staged int) (ipc.GitWriteRequest, bool) {
	if strings.TrimSpace(d.message) == "" || (d.amend && head == "") || (!d.amend && staged == 0) {
		return ipc.GitWriteRequest{}, false
	}
	if d.amend && d.expectedHead != "" {
		head = d.expectedHead
	}
	return ipc.GitWriteRequest{Action: ipc.GitCommitChanges, Message: d.message, Token: head, Amend: d.amend}, true
}

func (d *gitCommitDraft) recordResult(result ipc.GitWriteResult) {
	switch result.Status {
	case ipc.GitWriteHookRejected:
		d.hook = strings.TrimSpace(string(result.HookOutput))
		if d.hook == "" {
			d.hook = result.Code
		}
	case ipc.GitWriteSuccess:
		d.stopGitMessage()
		generation := d.generation
		*d = gitCommitDraft{generation: generation}
	}
}

func (w *Window) gitDraft() *gitCommitDraft {
	if w.gitDrafts == nil {
		w.gitDrafts = make(map[string]*gitCommitDraft)
	}
	key := w.gitRepoKey()
	w.inspection.git.workbench.draftKey = key
	draft := w.gitDrafts[key]
	if draft == nil {
		draft = new(gitCommitDraft)
		w.gitDrafts[key] = draft
	}
	return draft
}

func gitStagedCount(status *ipc.GitStatus) int {
	if status == nil {
		return 0
	}
	staged := 0
	for _, change := range status.Changes {
		if change.Index != "" && change.Index != "U" && change.Index != "?" && change.Worktree != "U" {
			staged++
		}
	}
	return staged
}

func (w *Window) gitCommitComposer(c *ui.Context) {
	g := &w.inspection.git
	draft := w.gitDraft()
	count := gitStagedCount(g.status)
	head := g.status.Head
	ui.Column(c, func() {
		if draft.hook != "" {
			ui.Scroll(c, func() {
				ui.Text(c, gitText("hookRejected")).Color(c.Theme.Error.Text)
				ui.Text(c, draft.hook).Size(c.Theme.FontSizeSM).Layout(layout.MinW(0))
			}, layout.MaxH(92), layout.MinW(0), layout.Shrink(0), layout.Pad(4))
			ui.Row(c, func() {
				if ui.Button(c, gitText("retry")).Small().Text().Disabled(g.workbench.busy).Clicked() {
					w.confirmGitCommit(false)
				}
				if ui.Button(c, gitText("skipHooks")).Small().Text().Disabled(g.workbench.busy).Clicked() {
					w.confirmGitCommit(true)
				}
			}, layout.Gap(4), layout.Middle(), layout.MinW(0), layout.Shrink(0)).Clip()
			if ui.Button(c, gitText("terminal")).Small().Text().Icon(lucide.Terminal).Clicked() {
				if intent, ok := draft.intent(head, count); ok {
					w.showGitTerminalAction(intent)
				}
			}
		}
		label := gitText("commitMessage")
		field := ui.TextArea(c, &draft.message).Rows(3).Placeholder(label).A11yLabel(label).Layout(layout.Stretch(), layout.MinW(0))
		if field.Changed() {
			w.invalidate()
		}
		draft.focused = field.Focused()
		if gitCommitSubjectLong(draft.message) {
			ui.Text(c, gitText("longSubject")).Size(c.Theme.FontSizeSM).Secondary().Ellipsis().Layout(layout.MinW(0))
		}
		ui.Row(c, func() {
			amend := draft.amend
			if ui.Checkbox(c, gitText("amend"), &amend).Disabled(head == "" || g.workbench.busy || g.workbench.mode == ipc.GitWriteTerminal).Changed() {
				w.setGitAmend(draft, amend)
			}
			ui.Spacer(c)
			w.gitMessageButton(c, draft, count)
			// Long labels (English) wrap the button below a narrow panel's checkbox.
		}, layout.Middle(), layout.Gap(8), layout.WrapItems(), layout.MinW(0), layout.Shrink(0))
		w.gitMessageNotices(c, draft)
		button := gitText("commitCount", "count", count)
		if draft.amend {
			button = gitText("amendCommit")
		} else if count == 0 {
			button = gitText("nothingStaged")
		}
		_, allowed := draft.intent(head, count)
		allowed = allowed && draft.generation.cancel == nil
		if ui.Button(c, button).Primary().Small().Layout(layout.Stretch()).Disabled(!allowed || g.workbench.busy || g.workbench.mode == "").Clicked() {
			w.submitGitCommit(false)
		}
	}, layout.Shrink(0), layout.MinW(0), layout.Pad(5), layout.Gap(5)).Semantics(a11y.RoleGroup, gitText("commitMessage"))
}

func (w *Window) setGitAmend(draft *gitCommitDraft, amend bool) {
	if !amend {
		draft.message, draft.previous = draft.previous, ""
		draft.amend, draft.expectedHead = false, ""
		draft.hook = ""
		return
	}
	w.requestGitWrite(ipc.GitWriteRequest{Action: ipc.GitCommitMessage}, nil, func(result ipc.GitWriteResult) {
		if result.Status == ipc.GitWriteSuccess {
			draft.previous, draft.message = draft.message, result.Message
			draft.amend, draft.expectedHead = true, result.Head
			draft.hook = ""
		}
	})
}

func (w *Window) confirmGitCommit(skip bool) {
	g := &w.inspection.git
	draft := w.gitDraft()
	intent, ok := draft.intent(g.status.Head, gitStagedCount(g.status))
	if !ok {
		return
	}
	title, detail := gitText("retry"), gitText("retryPrompt")
	if skip {
		title, detail = gitText("skipHooks"), gitText("skipHooksPrompt")
	}
	intent.SkipHooks, intent.Confirmed = skip, true
	w.confirmGitAction(title, detail, func() { w.runGitCommit(draft, intent) })
}

func (w *Window) submitGitCommit(skip bool) {
	g := &w.inspection.git
	if g.status == nil || g.workbench.mode == "" || g.workbench.busy {
		return
	}
	draft := w.gitDraft()
	intent, ok := draft.intent(g.status.Head, gitStagedCount(g.status))
	if !ok {
		return
	}
	if draft.hook != "" || skip {
		w.confirmGitCommit(skip)
		return
	}
	w.runGitCommit(draft, intent)
}

func (w *Window) runGitCommit(draft *gitCommitDraft, intent ipc.GitWriteRequest) {
	w.requestGitWrite(intent, nil, func(result ipc.GitWriteResult) {
		if result.Status == ipc.GitWriteSuccess && draft.message != intent.Message {
			draft.hook = ""
		} else {
			draft.recordResult(result)
		}
		if result.Status == ipc.GitWriteSuccess {
			if status := w.inspection.git.status; status != nil && result.Head != "" {
				status.Head, status.Unborn = result.Head, false
			}
			w.refreshGit(true)
		}
	})
}

func (w *Window) confirmGitSoftUndo() {
	g := &w.inspection.git
	if g.status == nil || g.status.Head == "" {
		return
	}
	head := g.status.Head
	w.confirmGitAction(gitText("undoCommit"), gitText("undoCommitPrompt", "head", head[:min(12, len(head))]), func() {
		w.requestGitWrite(ipc.GitWriteRequest{Action: ipc.GitSoftUndoCommit, Token: head}, nil, nil)
	})
}
