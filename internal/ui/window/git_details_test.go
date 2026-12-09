package window

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor/diffview"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

func TestGitHunkTitleFitsBetweenControls(t *testing.T) {
	title := "@@ -90,7 +90,7 @@ func " + strings.Repeat("longFunctionName", 10)
	g := gitInspection{hunks: []gitHunk{{title: title}}}
	d := ui.NewDriver(g.hunkBar, ui.DriverOptions{Width: 320, Height: 36, Accessibility: true})
	d.Settle()

	bounds := func(label string) geom.Rect {
		t.Helper()
		node, ok := d.A11yFind(a11y.RoleButton, label)
		if !ok {
			t.Fatalf("missing button %q", label)
		}
		return geom.Rect(node.Bounds)
	}
	button := bounds(title)
	caption, ok := d.FindText(title)
	if !ok || caption.X < button.X+4 || caption.Right() > button.Right()-4 ||
		caption.Y < button.Y || caption.Bottom() > button.Bottom() {
		t.Fatalf("hunk title %+v exceeds its padded button %+v", caption, button)
	}
	if left, right := bounds("上一处差异"), bounds("下一处差异"); caption.X <= left.Right() || caption.Right() >= right.X {
		t.Fatalf("hunk title %+v overlaps navigation controls %+v and %+v", caption, left, right)
	}
}

func TestGitDetailViews(t *testing.T) {
	for _, skin := range []string{"light", "dark"} {
		t.Run(skin, func(t *testing.T) {
			th := theme.Shadcn()
			if skin == "dark" {
				th = theme.Shadcn(theme.Dark())
			}
			tuneWindowTheme(th)
			w := &Window{}
			g := &w.inspection.git
			g.directory = "/workspace/demo"
			g.status = &ipc.GitStatus{Repository: true, Branch: "main", Upstream: "origin/main", Ahead: 2,
				Changes: []ipc.GitChange{{Path: []byte("src/settings.go"), Worktree: "M"}, {Path: []byte("README.md"), Index: "A"}, {Path: []byte("draft.txt"), Worktree: "?"}}}
			g.count = len(g.status.Changes)
			diff := &ipc.GitDiff{Before: []byte("port := 3090\n"), After: []byte("port := 3091\n"), Patch: []byte("@@ -1 +1 @@\n-port := 3090\n+port := 3091\n"), Added: 1, Removed: 1}
			g.setGitDiff(diff)
			commit := ipc.GitCommit{ID: "9e62d384cb015b3e04bc90ae96dac4715895bf78", Subject: "Update development port", Author: "Fixture", UnixTime: 1762254000, Message: "Update development port\n\nReserve a separate listener for the web demo."}
			g.commits = []ipc.GitCommit{commit}
			selected := gitSelection{Kind: ipc.WorktreeDiff, Path: g.status.Changes[0].Path}
			w.inspection.page = gitPage
			w.saveInspectionPreference(inspectionPreference{Git: selected})
			driver := ui.NewDriver(func(c *ui.Context) {
				ui.Column(c, func() { w.gitPage(c) }, layout.Fill())
			}, ui.DriverOptions{Width: 1060, Height: 600, Theme: th, Accessibility: true})
			t.Cleanup(func() { g.closeDiff(); g.closeAllDiffs() })
			deadline := time.Now().Add(2 * time.Second)
			var hasCharacters bool
			for !hasCharacters && time.Now().Before(deadline) {
				driver.Frame()
				if g.inline != nil {
					r, ready := g.inline.Result()
					hasCharacters = ready && len(r.Changes) == 1 && len(r.Changes[0].Inner) > 0
				}
				runtime.Gosched()
			}
			if !hasCharacters || g.inline.Options.Mode != diffview.Inline {
				t.Fatal("unified view did not compute the character diff")
			}
			writeRemoteToolsEvidence(t, "git-unified-"+skin, driver)
			g.parallel = true
			driver.Settle()
			if g.inline.Options.Mode != diffview.SideBySide {
				t.Fatal("side-by-side diff was not selected")
			}
			writeRemoteToolsEvidence(t, "git-side-by-side-"+skin, driver)
			g.allChanges = true
			all := &gitInspection{}
			all.setGitDiff(diff)
			g.allDiffs = map[string]*gitInspection{gitRowKey(selected): all}
			g.allClosed = map[string]bool{
				gitRowKey(gitSelection{Kind: ipc.StagedDiff, Path: []byte("README.md")}):    true,
				gitRowKey(gitSelection{Kind: ipc.UntrackedDiff, Path: []byte("draft.txt")}): true,
			}
			writeRemoteToolsEvidence(t, "git-all-changes-"+skin, driver)
			g.allChanges = false
			g.closeDiff()
			g.commit, g.changes = &commit, []ipc.GitChange{{Path: selected.Path, Index: "M", Added: 1, Removed: 1}}
			w.saveInspectionPreference(inspectionPreference{Git: gitSelection{Kind: ipc.CommitDiff, Commit: commit.ID}})
			driver.Settle()
			if _, ok := driver.FindText("1 个文件"); !ok {
				t.Fatal("commit detail statistics were not visible")
			}
			writeRemoteToolsEvidence(t, "git-commit-detail-"+skin, driver)
		})
	}
}

func TestGitDisplayBeforeIgnoresWhitespaceInContext(t *testing.T) {
	diff := &ipc.GitDiff{Before: []byte("one two\nvalue := 1\nthree four\n"), After: []byte("one   two\nvalue := 2\nthree   four\n"),
		Patch: []byte("@@ -1,3 +1,3 @@\n one   two\n-value := 1\n+value := 2\n three   four\n")}
	if got := gitDisplayBefore(diff, gitHunks(diff.Patch)); got != "one   two\nvalue := 1\nthree   four\n" {
		t.Fatalf("display text = %q", got)
	}
}
