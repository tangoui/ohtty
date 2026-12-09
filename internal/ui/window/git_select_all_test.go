package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

func TestGitSelectAllState(t *testing.T) {
	for _, test := range []struct {
		name                   string
		changes                []ipc.GitChange
		checked, mixed, hidden bool
		action                 ipc.GitWriteAction
		staged, total          int
	}{
		{"nothing staged", []ipc.GitChange{{Path: []byte("a"), Worktree: "M"}, {Path: []byte("b"), Worktree: "?"}}, false, false, false, ipc.GitStageAll, 0, 2},
		{"some staged", []ipc.GitChange{{Path: []byte("a"), Index: "M"}, {Path: []byte("b"), Worktree: "?"}}, false, true, false, ipc.GitStageAll, 1, 2},
		{"partly staged file", []ipc.GitChange{{Path: []byte("a"), Index: "M", Worktree: "M"}}, false, true, false, ipc.GitStageAll, 0, 1},
		{"all staged", []ipc.GitChange{{Path: []byte("a"), Index: "M"}, {Path: []byte("b"), Index: "A"}}, true, false, false, ipc.GitUnstageAll, 2, 2},
		{"conflicts only", []ipc.GitChange{{Path: []byte("a"), Index: "U", Worktree: "U"}}, false, false, true, "", 0, 0},
		{"clean", nil, false, false, true, "", 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := gitSelectAll(gitWorkbenchGroups(&ipc.GitStatus{Changes: test.changes}))
			if s.checked != test.checked || s.mixed != test.mixed || (s.total == 0) != test.hidden ||
				s.action != test.action || s.staged != test.staged || s.total != test.total {
				t.Fatalf("state = %+v", s)
			}
		})
	}
}

func TestGitSelectAllCheckbox(t *testing.T) {
	w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.GitV1}}}
	g := &w.inspection.git
	g.workbench.mode = ipc.GitWriteLocal
	g.status = &ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{
		{Path: []byte("a.txt"), Index: "M"},
		{Path: []byte("b.txt"), Worktree: "?"},
	}}
	th := theme.Shadcn()
	tuneWindowTheme(th)
	d := ui.NewDriver(func(c *ui.Context) { ui.Column(c, func() { w.gitWorkbenchChanges(c, nil) }, layout.Fill()) },
		ui.DriverOptions{Width: 360, Height: 300, Theme: th, Accessibility: true})
	d.Settle()
	box, ok := d.A11yFind(a11y.RoleCheckbox, gitText("selectAll"))
	if !ok {
		t.Fatalf("missing the select-all checkbox in %s", d.AccessibilityTree().Dump())
	}
	if box.States&a11y.Disabled != 0 {
		t.Fatal("select-all is disabled")
	}
	file, _ := d.A11yFind(a11y.RoleCheckbox, gitActionLabel(ipc.GitStage)+" b.txt")
	if box.Bounds.X != file.Bounds.X || box.Bounds.Y >= file.Bounds.Y {
		t.Fatalf("select-all at %v, file checkbox at %v", box.Bounds, file.Bounds)
	}
}
