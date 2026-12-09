package window

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

func TestInspectionContentFollowsSelectedWorkspaceTab(t *testing.T) {
	dir := t.TempDir()
	session := model.Session{ID: "example", Dir: dir, ActiveTab: "terminal", Tabs: []model.Tab{
		{ID: "terminal", Kind: model.TerminalTab}, {ID: "files", Kind: model.FilesTab, Directory: dir},
		{ID: "git", Kind: model.GitTab, Directory: dir},
	}}
	w := Window{state: model.State{Sessions: []model.Session{session}}}
	w.view.session, w.view.tab = session.ID, "terminal"
	w.loadCurrentTabs()
	for _, selection := range []struct{ id, page string }{{"files", filesPage}, {"git", gitPage}, {"terminal", terminalPage}} {
		w.activateTabLocally(selection.id)
		w.syncInspection(&session, session.Tab(selection.id))
		if w.inspection.page != selection.page || w.tabs.active != selection.id {
			t.Fatalf("workspace tab %q rendered page %q with active tab %q", selection.id, w.inspection.page, w.tabs.active)
		}
	}
}

func TestGitAddedFileShowsOnlyAddedLines(t *testing.T) {
	patch := []byte("diff --git a/fixture.txt b/fixture.txt\nnew file mode 100644\n--- /dev/null\n+++ b/fixture.txt\n@@ -0,0 +1,2 @@\n+first\n+second\n")
	g := gitInspection{diff: &ipc.GitDiff{After: []byte("first\nsecond\n"), Patch: patch}, hunks: gitHunks(patch)}
	defer g.closeDiff()
	var w Window
	driver := ui.NewDriver(func(c *ui.Context) {
		ui.Column(c, func() { w.showGitDiff(c, gitSelection{Path: []byte("fixture.txt")}, &g) }, layout.Fill())
	}, ui.DriverOptions{Width: 480, Height: 320, Accessibility: true})
	driver.Settle()
	node, ok := driver.A11yFind(a11y.RoleTextbox, "Git 差异")
	if !ok || !node.States.Has(a11y.ReadOnly) || g.patch == nil {
		t.Fatalf("added file diff is not a read-only patch: %+v", node)
	}
	if got := g.patch.Snapshot().String(); got != "+first\n+second" {
		t.Fatalf("added file diff = %q, want two added lines", got)
	}
}

func TestGitRefreshCoalescesAndKeepsNewestSessionVersion(t *testing.T) {
	var refresh gitRefresh
	start := time.Unix(1, 0)
	if wait := refresh.observe(start, 1); wait != gitRefreshDelay {
		t.Fatalf("first delay = %v", wait)
	}
	if wait := refresh.observe(start.Add(time.Millisecond), 4); wait != 0 || refresh.version != 4 {
		t.Fatalf("coalesced version = %d, delay = %v", refresh.version, wait)
	}
	refresh.reset()
	if wait := refresh.observe(start.Add(time.Second), 4); wait != 0 {
		t.Fatalf("replayed version scheduled = %v", wait)
	}
	if wait := refresh.observe(start.Add(time.Second), 5); wait != gitRefreshDelay {
		t.Fatalf("next version delay = %v", wait)
	}
}

func BenchmarkInspectionDiffScroll(b *testing.B) {
	var before, after strings.Builder
	for i := range 18000 {
		fmt.Fprintf(&before, "line %05d original\n", i)
		value := "original"
		if i%47 == 0 {
			value = "modified"
		}
		fmt.Fprintf(&after, "line %05d %s\n", i, value)
	}
	var w Window
	g := &w.inspection.git
	g.diff = &ipc.GitDiff{Before: []byte(before.String()), After: []byte(after.String())}
	defer g.closeDiff()
	th := workspaceTheme(false, nil)
	driver := ui.NewDriver(func(c *ui.Context) {
		ui.Column(c, func() { w.showGitDiff(c, gitSelection{Path: []byte("large.txt")}, g) }, layout.Fill())
	}, ui.DriverOptions{Width: 720, Height: 520, Theme: th})
	deadline := time.Now().Add(5 * time.Second)
	for {
		driver.Frame()
		if _, ready := g.inline.Result(); ready {
			break
		}
		if time.Now().After(deadline) {
			b.Fatal("diff did not become ready")
		}
		time.Sleep(time.Millisecond)
	}
	b.ResetTimer()
	startOffset := g.inline.Modified.ScrollTop()
	scrolled := false
	for i := 0; i < b.N; i++ {
		dy := float32(310)
		if i%2 == 0 {
			dy = -dy
		}
		driver.Inject(input.Scroll{Pos: geom.Pt(300, 240), DY: dy})
		driver.Advance(16 * time.Millisecond)
		driver.Frame()
		scrolled = scrolled || g.inline.Modified.ScrollTop() != startOffset
	}
	if !scrolled && b.N > 1 {
		b.Fatal("scroll input left the viewport unchanged")
	}
}

func TestGitChangeCountAndHunkRanges(t *testing.T) {
	status := ipc.GitStatus{Changes: []ipc.GitChange{
		{Path: []byte("one"), Index: "M", Worktree: "M"},
		{Path: []byte("two"), Worktree: "?"},
		{Path: []byte("one"), Worktree: "U"},
	}}
	if n := gitChangeCount(&status); n != 2 {
		t.Fatalf("change count = %d", n)
	}
	hunks := gitHunks([]byte("diff --git a/file b/file\n@@ -10,3 +14,4 @@ func name\n+added\n@@ -29 +32,0 @@ tail\n"))
	if len(hunks) != 2 || hunks[0].newLine != 14 || hunks[1].newLine != 32 || hunks[0].title != "@@ -10,3 +14,4 @@ func name" {
		t.Fatalf("hunks = %+v", hunks)
	}
}
