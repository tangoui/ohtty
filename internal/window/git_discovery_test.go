package window

import (
	"reflect"
	"testing"

	"github.com/tangoui/ohssh/internal/client"
	"github.com/tangoui/ohssh/internal/ipc"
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
	repo := ipc.GitRepositoryEntry{Path: []byte("projects/ohssh"), Kind: "repository", Branch: "main", Changes: 2}
	linked := ipc.GitRepositoryEntry{Path: []byte("projects/ohssh-ui"), Kind: "worktree", Branch: "ui/sidebar"}
	child := ipc.GitRepositoryEntry{Path: []byte("projects/ohssh/fixture"), Kind: "submodule", Branch: "HEAD"}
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
			button, ok := git.A11yFind(a11y.RoleButton, "工作树 · projects/ohssh")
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
