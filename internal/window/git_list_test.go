package window

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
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
	if _, ok := d.A11yFind(a11y.RoleButton, "加载更多提交"); ok {
		t.Fatal("history still uses a load more button instead of loading on scroll")
	}
	count, ok := d.FindText("3")
	if !ok || count.X <= all.Bounds.X+all.Bounds.W/2 || count.Y < all.Bounds.Y || count.Y+count.H > all.Bounds.Y+all.Bounds.H {
		t.Fatalf("missing the right-aligned change count in row %+v, got %+v", all.Bounds, count)
	}
	g.count = 0
	d.Settle()
	if all, ok := d.A11yFind(a11y.RoleButton, "全部改动"); !ok || all.States&a11y.Disabled == 0 {
		t.Fatal("all changes should be disabled at zero changes")
	}
}

func TestGitListTopRowsAlign(t *testing.T) {
	w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.GitV1}}}
	w.inspection.git.count = 3
	th := theme.Shadcn()
	tuneWindowTheme(th)
	// A distinct color lets the offscreen frame identify the decorative icons.
	ink := color.RGBA{R: 255, B: 255, A: 255}
	th.TextSecondary = theme.Color(ink)
	th.TextTertiary = theme.Color(ink)
	d := ui.NewDriver(func(c *ui.Context) { ui.Column(c, func() { w.gitList(c) }, layout.Fill()) },
		ui.DriverOptions{Width: 420, Height: 180, Theme: th, Accessibility: true})
	frame := d.Settle()
	measure := func(label string) (rowHeight, textX, textHeight, iconX float32) {
		row, hasRow := d.A11yFind(a11y.RoleButton, label)
		name, hasName := d.FindText(label)
		if !hasRow || !hasName {
			t.Fatalf("missing button or text for %q", label)
		}
		return row.Bounds.H, name.X, name.H, gitListIconCenterX(t, frame, row.Bounds, name.X, ink)
	}
	allHeight, allTextX, allTextHeight, allIconX := measure("全部改动")
	historyHeight, historyTextX, historyTextHeight, historyIconX := measure("提交历史")
	if allHeight != historyHeight {
		t.Errorf("row heights differ: all changes %g, commit history %g", allHeight, historyHeight)
	}
	if math.Abs(float64(allTextX-historyTextX)) > 1 {
		t.Errorf("text left edges differ: all changes %g, commit history %g", allTextX, historyTextX)
	}
	if allTextHeight != historyTextHeight {
		t.Errorf("text heights differ: all changes %g, commit history %g", allTextHeight, historyTextHeight)
	}
	if math.Abs(float64(allIconX-historyIconX)) > 1 {
		t.Errorf("icon centers differ: all changes %g, commit history %g", allIconX, historyIconX)
	}
}

func gitListIconCenterX(t *testing.T, frame *image.RGBA, row a11y.Rect, textX float32, ink color.RGBA) float32 {
	t.Helper()
	left, right := int(textX), -1
	for y := int(row.Y); y < int(row.Y+row.H); y++ {
		for x := int(row.X); x < int(textX); x++ {
			if frame.RGBAAt(x, y) == ink {
				left, right = min(left, x), max(right, x)
			}
		}
	}
	if right < left {
		t.Fatalf("no icon pixels found before text at x=%g in row %+v", textX, row)
	}
	return float32(left+right+1) / 2
}
