package window

import (
	"fmt"
	"math"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

func TestGitHistoryNeedsMore(t *testing.T) {
	for _, tc := range []struct {
		more, loading bool
		end, rows     int
		want          bool
	}{
		{more: true, end: 40, rows: 40, want: true},    // the last row is rendered
		{more: true, end: 36, rows: 40, want: true},    // within the prefetch margin
		{more: true, end: 20, rows: 40, want: false},   // far from the end
		{more: false, end: 40, rows: 40, want: false},  // no further pages
		{more: true, loading: true, end: 40, rows: 40}, // a page is already on its way
	} {
		if got := gitHistoryNeedsMore(tc.more, tc.loading, tc.end, tc.rows); got != tc.want {
			t.Errorf("gitHistoryNeedsMore(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

func TestGitListHeaderRowsMatchCommitRows(t *testing.T) {
	w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.GitV1}}}
	g := &w.inspection.git
	g.status = &ipc.GitStatus{Repository: true}
	g.count = 3
	g.historyMore = true
	for i := range 6 {
		g.commits = append(g.commits, ipc.GitCommit{ID: fmt.Sprintf("%040d", i), Subject: fmt.Sprintf("commit %d", i)})
	}
	th := theme.Shadcn()
	tuneWindowTheme(th)
	d := ui.NewDriver(func(c *ui.Context) { ui.Column(c, func() { w.gitList(c) }, layout.Fill()) },
		ui.DriverOptions{Width: 420, Height: 500, Theme: th, Accessibility: true})
	d.Settle()
	all, ok := d.A11yFind(a11y.RoleButton, "全部改动")
	if !ok {
		t.Fatal("missing the all changes row")
	}
	commit, ok := d.A11yFind(a11y.RoleButton, "commit 0")
	if !ok {
		t.Fatal("missing the first commit row")
	}
	if all.Bounds.H != commit.Bounds.H || math.Abs(float64(all.Bounds.X-commit.Bounds.X)) > 1 {
		t.Fatalf("all changes row %+v does not line up with commit rows %+v", all.Bounds, commit.Bounds)
	}
	allText, _ := d.FindText("全部改动")
	commitText, _ := d.FindText("commit 0")
	if allText.H != commitText.H {
		t.Fatalf("all changes text %+v is not the commit row size %+v", allText, commitText)
	}
	history, ok := d.FindText("提交历史")
	if !ok || history.H >= commitText.H {
		t.Fatalf("commit history header %+v should be a smaller section label than %+v", history, commitText)
	}
	if _, ok := d.A11yFind(a11y.RoleButton, "加载更多提交"); ok {
		t.Fatal("history still uses a load more button instead of loading on scroll")
	}
}
