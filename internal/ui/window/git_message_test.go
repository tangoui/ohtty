package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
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

// The amend checkbox and the generate button share one row; generation
// notices sit below it, above the commit button.
func TestGitMessageControlsShareARow(t *testing.T) {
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
			commit := find(a11y.RoleButton, gitText("commitCount", "count", 1))
			if button.States&a11y.Disabled != 0 {
				t.Fatal("generate cannot be retried after signing in")
			}
			middle := func(n a11y.Node) float32 { return n.Bounds.Y + n.Bounds.H/2 }
			oneRow := middle(button)-middle(amend) >= -1 && middle(button)-middle(amend) <= 1 && button.Bounds.X > amend.Bounds.X+amend.Bounds.W
			if language == i18n.Chinese && !oneRow || button.Bounds.X+button.Bounds.W > 220 ||
				!oneRow && button.Bounds.Y < amend.Bounds.Y+amend.Bounds.H {
				t.Fatalf("generate and amend are not one row: button=%+v amend=%+v", button.Bounds, amend.Bounds)
			}
			rowBottom := max(button.Bounds.Y+button.Bounds.H, amend.Bounds.Y+amend.Bounds.H)
			for _, message := range []a11y.Node{notice, truncated} {
				if message.Bounds.H <= 0 || message.Bounds.Y < rowBottom ||
					message.Bounds.Y+message.Bounds.H > commit.Bounds.Y || message.Bounds.X+message.Bounds.W > 220 {
					t.Fatalf("AI status overlaps the composer: row bottom=%v notice=%+v commit=%+v", rowBottom, message.Bounds, commit.Bounds)
				}
			}
		})
	}
}
