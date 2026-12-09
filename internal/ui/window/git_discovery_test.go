package window

import (
	"image"
	"reflect"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

func TestDiscoveredRepositoriesGroupAndSort(t *testing.T) {
	entry := func(path, parent, kind string) ipc.GitRepositoryEntry {
		return ipc.GitRepositoryEntry{Path: []byte(path), Parent: []byte(parent), Kind: kind}
	}
	rows := groupGitRepositories([]ipc.GitRepositoryEntry{
		entry("z", "", "repository"), entry("b-linked", "a", "worktree"), entry("a/module", "", "submodule"), entry("a", "", "repository"),
	})
	if len(rows) != 2 || string(rows[0].entry.Path) != "a" || string(rows[1].entry.Path) != "z" {
		t.Fatalf("roots = %+v", rows)
	}
	var paths []string
	for _, item := range rows[0].children {
		paths = append(paths, string(item.Path))
	}
	if !reflect.DeepEqual(paths, []string{"a/module", "b-linked"}) {
		t.Fatalf("children = %v", paths)
	}
}

func TestGitDiscoveryView(t *testing.T) {
	repo := ipc.GitRepositoryEntry{Path: []byte("projects/ohtty"), Kind: "repository", Branch: "main", Changes: 2}
	linked := ipc.GitRepositoryEntry{Path: []byte("projects/ohtty-ui"), Kind: "worktree", Branch: "ui/sidebar"}
	child := ipc.GitRepositoryEntry{Path: []byte("projects/ohtty/fixture"), Kind: "submodule", Branch: "HEAD"}
	for _, name := range []string{"light", "dark"} {
		t.Run(name, func(t *testing.T) {
			th := theme.Shadcn()
			if name == "dark" {
				th = theme.Shadcn(theme.Dark())
			}
			tuneWindowTheme(th)
			options := ui.DriverOptions{Width: 960, Height: 500, Theme: th, Accessibility: true}
			w := Window{home: "/home/demo", client: &client.Client{}}
			w.client.Welcome.Capabilities = ipc.GitDiscoveryV1
			w.inspection.git = gitInspection{directory: "/home/demo", status: &ipc.GitStatus{}, discovery: &ipc.GitDiscovery{
				Entries: []ipc.GitRepositoryEntry{repo, child, linked},
			}, discoveredWorktrees: map[string][]ipc.GitRepositoryEntry{string(repo.Path): {linked}}}
			git := ui.NewDriver(func(c *ui.Context) {
				ui.Column(c, func() { w.gitPage(c) }, layout.Fill())
			}, options)
			git.Settle()
			if _, ok := git.FindText("发现的仓库"); !ok {
				t.Fatal("discovery list not visible")
			}
			writeRemoteToolsEvidence(t, "git-discovery-"+name, git)
			button, ok := git.A11yFind(a11y.RoleButton, "工作树 · projects/ohtty")
			if !ok {
				t.Fatal("missing worktree toggle")
			}
			git.Click(geom.Pt(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2))
			if w.inspection.git.expandedRepository != string(repo.Path) {
				t.Fatal("repository worktrees did not expand")
			}
			writeRemoteToolsEvidence(t, "git-worktrees-"+name, git)
		})
	}
}

func TestGitDiscoveryLimitNoticeDoesNotOverlapRows(t *testing.T) {
	w := Window{home: "/home/demo", client: &client.Client{}}
	w.client.Welcome.Capabilities = ipc.GitDiscoveryV1
	w.inspection.git = gitInspection{directory: "/home/demo", status: &ipc.GitStatus{}, discovery: &ipc.GitDiscovery{
		Limited: true,
		Entries: []ipc.GitRepositoryEntry{{Path: []byte("projects/alpha"), Kind: "repository", Branch: "main"}},
	}}
	d := ui.NewDriver(func(c *ui.Context) {
		ui.Column(c, func() { w.gitPage(c) }, layout.Fill())
	}, ui.DriverOptions{Width: 960, Height: 400, Accessibility: true})
	d.Settle()
	notice, ok := d.FindText("目录较多，只扫描了一部分，可能还有仓库没有列出")
	if !ok {
		t.Fatal("missing scan limit notice")
	}
	row, ok := d.FindText("alpha")
	if !ok {
		t.Fatal("missing repository row")
	}
	if notice.Bottom() > row.Y {
		t.Fatalf("notice %+v overlaps repository row %+v", notice, row)
	}
}

func TestGitDiscoveryRescanSitsAtEndOfHeader(t *testing.T) {
	for _, loading := range []bool{false, true} {
		w := Window{home: "/home/demo", client: &client.Client{}}
		w.client.Welcome.Capabilities = ipc.GitDiscoveryV1
		w.inspection.git = gitInspection{directory: "/home/demo", status: &ipc.GitStatus{}, discoveryLoading: loading, discovery: &ipc.GitDiscovery{
			Entries: []ipc.GitRepositoryEntry{{Path: []byte("projects/alpha"), Kind: "repository", Branch: "main"}},
		}}
		th := theme.Shadcn()
		tuneWindowTheme(th)
		d := ui.NewDriver(func(c *ui.Context) {
			ui.Column(c, func() { w.gitPage(c) }, layout.Fill())
		}, ui.DriverOptions{Width: 960, Height: 400, Theme: th, Accessibility: true})
		d.Settle()
		title, ok := d.FindText("发现的仓库")
		if !ok {
			t.Fatal("missing discovery title")
		}
		buttons := d.A11yFindAll(a11y.RoleButton, "重新扫描")
		if len(buttons) != 1 {
			t.Fatalf("loading=%v: want one rescan button, got %d", loading, len(buttons))
		}
		b := buttons[0].Bounds
		titleMid, buttonMid := title.Y+title.H/2, b.Y+b.H/2
		if d := titleMid - buttonMid; d > 3 || d < -3 {
			t.Fatalf("loading=%v: rescan %+v not on the title row %+v", loading, b, title)
		}
		if b.X+b.W < 960-40 {
			t.Fatalf("loading=%v: rescan %+v is not at the right end", loading, b)
		}
		// The filter is as tall as the rescan button so the header is one compact
		// row. Accessibility bounds only cover the text, so measure the border.
		field := d.A11yFindAll(a11y.RoleTextbox, "过滤仓库")
		if len(field) != 1 || field[0].Bounds.W < 200 {
			t.Fatalf("loading=%v: want one wide discovery filter, got %+v", loading, field)
		}
		if h := paintedFieldHeight(d.Frame(), field[0].Bounds); h > int(b.H) {
			t.Fatalf("loading=%v: discovery filter is %d px tall, taller than the %v px rescan button", loading, h, b.H)
		}
	}
}

// paintedFieldHeight scans up and down from the empty right part of a text
// field until it meets the border, returning the outer height in pixels.
func paintedFieldHeight(frame *image.RGBA, text a11y.Rect) int {
	x, mid := int(text.X+text.W)-6, int(text.Y+text.H/2)
	fill := frame.RGBAAt(x, mid)
	edge := func(step int) int {
		for y := mid; y >= 0 && y < frame.Bounds().Dy(); y += step {
			p := frame.RGBAAt(x, y)
			if absDiff(p.R, fill.R)+absDiff(p.G, fill.G)+absDiff(p.B, fill.B) > 24 {
				return y
			}
		}
		return mid
	}
	return edge(1) - edge(-1) + 1
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
