package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

func TestGitMessageDraft(t *testing.T) {
	draft := gitCommitDraft{message: "original"}
	draft.generation.serial = 7
	draft.applyGitMessage(7, ipc.GitMessageEvent{Token: "first", Status: "streaming", Text: "Draft"})
	if draft.message != "Draft" {
		t.Fatalf("first fragment = %q", draft.message)
	}
	draft.applyGitMessage(7, ipc.GitMessageEvent{Token: "other", Status: "streaming", Text: "wrong"})
	draft.generation.serial++
	draft.applyGitMessage(7, ipc.GitMessageEvent{Token: "first", Status: "streaming", Text: "late"})
	if draft.message != "Draft" {
		t.Fatalf("stopped draft = %q", draft.message)
	}
	draft.message += " edited"
	if draft.message != "Draft edited" {
		t.Fatal("generated draft is not editable")
	}
}

func TestGitMessageNoticeFitsAboveAmend(t *testing.T) {
	previous := i18n.Current()
	t.Cleanup(func() { i18n.SetCurrent(previous) })
	for _, language := range []i18n.Language{i18n.Chinese, i18n.English} {
		t.Run(string(language), func(t *testing.T) {
			i18n.SetCurrent(language)
			w := Window{}
			w.inspection.git.status = &ipc.GitStatus{Head: "fixture", Changes: []ipc.GitChange{{Index: "M"}}}
			w.inspection.git.workbench.mode = ipc.GitWriteLocal
			draft := w.gitDraft()
			draft.generation.status, draft.generation.detail = "sign-in", "codex"
			draft.generation.truncated = true
			driver := ui.NewDriver(w.gitCommitComposer, ui.DriverOptions{
				Width: 220, Height: 270, Accessibility: true, Theme: configuredWorkspaceTheme(false, terminalAppearance{}),
			})
			driver.Settle()
			find := func(role a11y.Role, label string) a11y.Node {
				t.Helper()
				node, ok := driver.A11yFind(role, label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return *node
			}
			button := find(a11y.RoleButton, gitText("aiGenerate"))
			notice := find(a11y.RoleText, gitText("ai.sign-in", "command", "codex login"))
			truncated := find(a11y.RoleText, gitText("aiTruncated"))
			amend := find(a11y.RoleCheckbox, gitText("amend"))
			if button.States&a11y.Disabled != 0 {
				t.Fatal("generate cannot be retried after signing in")
			}
			for _, message := range []a11y.Node{notice, truncated} {
				if message.Bounds.H <= 0 || message.Bounds.Y < button.Bounds.Y+button.Bounds.H ||
					message.Bounds.Y+message.Bounds.H > amend.Bounds.Y || message.Bounds.X+message.Bounds.W > 220 {
					t.Fatalf("AI status overlaps the composer: button=%+v notice=%+v amend=%+v", button.Bounds, message.Bounds, amend.Bounds)
				}
			}
		})
	}
}
