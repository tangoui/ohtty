package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func filesWorkbenchFixture(t *testing.T, dir string) {
	t.Helper()
	write := func(name, contents string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(exit int, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=Fixture",
			"-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false"}, args...)...)
		output, err := cmd.CombinedOutput()
		if err != nil && (exit == 0 || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit) ||
			err == nil && exit != 0 {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	git(0, "init", "-b", "main")
	source := "package main\n\nfunc main() {}\n"
	write("src/main.go", source)
	write("src/gone/deleted.go", "package deleted\n\nconst removed = 123\n")
	write("src/before.go", "package before\n")
	write("clean.txt", "clean\n")
	write("README.md", "# Files workbench\n")
	write("conflict.txt", "base\n")
	git(0, "add", ".")
	git(0, "commit", "-m", "Base")
	git(0, "switch", "-c", "other")
	write("conflict.txt", "other\n")
	git(0, "commit", "-am", "Other")
	git(0, "switch", "main")
	write("conflict.txt", "main\n")
	git(0, "commit", "-am", "Main")
	git(1, "merge", "other")
	git(0, "mv", "src/before.go", "src/renamed.go")
	git(0, "rm", "src/gone/deleted.go")
	write("src/added.go", source)
	git(0, "add", "src/added.go")
	write(".hidden.go", source)
	write("README.md", "# Files workbench\n\nReview changes by file type.\n")
	write("config.json", "{\"wrap\":true}\n")
	write("preview.svg", "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"32\" height=\"32\"><circle cx=\"16\" cy=\"16\" r=\"12\"/></svg>\n")
	write("run.sh", "#!/bin/sh\nprintf 'Files workbench\\n'\n")
	write("src/main.go", source+"\n// "+strings.Repeat("The file workbench wraps this long comment. ", 12)+"\n")
}

func filesWorkbenchTab(t *testing.T, remote *client.Client, dir, name string) (session, tab string) {
	t.Helper()
	var created, files ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: dir, Name: name, Command: model.Command{Kind: model.Shell}}, &created); err != nil {
		t.Fatal(err)
	}
	if err := remote.Call(t.Context(), ipc.Control{Op: "openInspectionTab", SessionID: created.SessionID,
		TabKind: model.FilesTab, Inspect: ipc.InspectionRequest{UseSessionDir: true}}, &files); err != nil {
		t.Fatal(err)
	}
	return created.SessionID, files.TabID
}

func filesWorkbenchHome(t *testing.T) string {
	t.Helper()
	caches, err := exec.CommandContext(t.Context(), "go", "env", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	modules, build, _ := strings.Cut(strings.TrimSpace(string(caches)), "\n")
	t.Setenv("GOMODCACHE", modules)
	t.Setenv("GOCACHE", build)
	fixtureHome, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fixtureHome)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(fixtureHome, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(fixtureHome, ".codex"))
	t.Setenv("SSH_AUTH_SOCK", "")
	return fixtureHome
}

func TestE2EFilesWorkbench(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	for _, appearance := range []string{"light", "dark"} {
		for _, width := range []int{1100, 1440} {
			name := fmt.Sprintf("%s-%d", appearance, width)
			t.Run(name, func(t *testing.T) {
				fixtureHome := filesWorkbenchHome(t)
				t.Setenv("OHTTY_E2E_WINDOW_WIDTH", fmt.Sprint(width))
				t.Setenv("TANGO_LAUNCH_BACKGROUND", "0")
				isolateGitWorkbenchTools(t)
				profile, daemon, remote := workspaceFixture(t)
				repo := filepath.Join(fixtureHome, "projects", "repo")
				if err := os.MkdirAll(repo, 0700); err != nil {
					t.Fatal(err)
				}
				filesWorkbenchFixture(t, repo)
				session, tab := filesWorkbenchTab(t, remote, repo, "文件工作台")
				win := launchGitFixtureWindow(t, profile, appearance, session, tab)
				tree := func(name string) *automation.Locator { return win.Find(a11y.RoleTreeItem, name) }
				button := func(name string) *automation.Locator { return win.Find(a11y.RoleButton, name) }
				label := func(name string) *automation.Locator { return win.Find(a11y.RoleText, name) }
				menu := func(name string) *automation.Locator { return win.Find(a11y.RoleMenuItem, name) }
				stash := func(scene string) {
					if dir := os.Getenv("OHTTY_FILES_WB_EVIDENCE"); dir != "" {
						win.Move(4, 4)
						win.SaveScreenshot(filepath.Join(dir, scene+"-"+name+".png"))
					}
				}
				filter := win.Find(a11y.RoleTextbox, "按文件名筛选")
				chip := button("仅改动")
				if got := win.Find(a11y.RoleWindow, "").Bounds().W; got != float32(width) {
					t.Fatalf("window width %v, want %d", got, width)
				}
				checkToolbar := func() {
					t.Helper()
					prev := filter.Bounds()
					for _, control := range []string{"仅改动", "视图", "快速打开文件", "全文搜索", "刷新文件"} {
						b := button(control).Bounds()
						if prev.X+prev.W > b.X+1 || prev.Y+prev.H <= b.Y || b.Y+b.H <= prev.Y {
							t.Fatalf("toolbar control %q overlaps or wraps: %+v, %+v", control, prev, b)
						}
						prev = b
					}
				}
				checkToolbar()
				tree("src").Click()
				tree("main.go").Click()
				editor := win.Find(a11y.RoleTextbox, "文件预览")
				editor.Wait()
				button("看改动").Wait()
				label("Go").Wait()
				label("已修改").Wait()
				label("●").Wait()
				stash("tree")

				chip.Click()
				chip.WaitState(a11y.Selected)
				checkToolbar()
				tree("clean.txt").WaitGone()
				for _, file := range []string{".hidden.go", "deleted.go", "added.go", "renamed.go", "conflict.txt",
					"README.md", "config.json", "preview.svg", "run.sh"} {
					tree(file).Wait()
				}
				for _, code := range []string{"M", "A", "D", "R", "U"} {
					label(code).Wait()
				}
				stash("changes")
				filter.Type(" MAIN ")
				tree("deleted.go").WaitGone()
				tree("main.go").Wait()
				win.Press("CmdOrCtrl+A")
				win.Press("Backspace")
				tree("deleted.go").Wait()

				if width != 1100 || appearance != "light" {
					return
				}

				button("视图").Click()
				win.Find(a11y.RoleNone, "长行换行").Click()
				button("视图").Click()
				win.Find(a11y.RoleNone, "长行换行").Click()
				editor.Click()
				win.Type("// draft\n")
				label("未保存的修改").Wait()
				button("src").Click()
				button("取消").Click()
				label("未保存的修改").Wait()
				win.Press("CmdOrCtrl+S")
				waitWorkspaceDisk(t, win, repo, "src/main.go", "// draft")
				button("src").Click()
				button("会话目录").Wait()
				chip.Click()
				tree("deleted.go").Click()
				win.Find(a11y.RoleButton, "staged D deleted.go").WaitState(a11y.Selected)
				win.Find(a11y.RoleGroup, "Git 差异").WaitState(a11y.ReadOnly)
				win.FindContains(a11y.RoleTab, "文件 · src").Click()
				button("会话目录").Click()
				win.FindContains(a11y.RoleTab, "文件 · repo").WaitState(a11y.Selected)
				tree("src").Click()
				tree("main.go").Click()
				button("看改动").Wait()
				main := tree("main.go").Bounds()
				win.RightClick(main.X+main.W/2, main.Y+main.H/2)
				menu("在 Git 中查看改动").Click()
				win.Find(a11y.RoleButton, "worktree M main.go").WaitState(a11y.Selected)
				win.FindContains(a11y.RoleTab, "文件 · repo").Click()
				button("在终端打开").Click()
				win.Find(a11y.RoleTextbox, "Terminal").Wait()
				state := daemon.State()
				active := state.Session(session).Tab(state.Session(session).ActiveTab)
				if active == nil || len(active.Panes) == 0 || active.Panes[0].CurrentDir != filepath.Join(repo, "src") {
					t.Fatalf("terminal did not open in src: %+v", active)
				}
				win.FindContains(a11y.RoleTab, "文件 · repo").Click()
				chip.Click()
				tree("clean.txt").WaitGone()
				state = daemon.State()
				tabs := state.Session(session).Tabs
				rootTab := slices.IndexFunc(tabs, func(tab model.Tab) bool {
					return tab.Kind == model.FilesTab && tab.Directory == repo
				})
				if rootTab < 0 {
					t.Fatal("session has no file tab at the repository root")
				}
				read := ipc.Control{Op: "openDocument", SessionID: session, TabID: tabs[rootTab].ID, Inspect: ipc.InspectionRequest{
					Path: []byte("clean.txt"), Root: repo,
				}}
				var doc ipc.Result
				if err := remote.Call(t.Context(), read, &doc); err != nil {
					t.Fatal(err)
				}
				read.Op = "saveDocument"
				read.Inspect.DocumentRevision = doc.Inspect.File.Revision
				read.Inspect.DocumentData = []byte("changes from another connection\n")
				if err := remote.Call(t.Context(), read, nil); err != nil {
					t.Fatal(err)
				}
				tree("clean.txt").Wait()
			})
		}
	}
}

func TestE2EFilesWorkbenchGitLimit(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	filesWorkbenchHome(t)
	isolateGitWorkbenchTools(t)
	profile, _, remote := workspaceFixture(t)
	repo := filepath.Join(profile, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	filesWorkbenchFixture(t, repo)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	trigger := filepath.Join(tools, "limit")
	wrapper := fmt.Sprintf("#!/bin/sh\nfor arg do\n  if [ \"$arg\" = status ] && [ -f '%s' ]; then\n    exec /usr/bin/head -c 3145729 /dev/zero\n  fi\ndone\nexec '%s' \"$@\"\n", trigger, realGit)
	if err := os.WriteFile(filepath.Join(tools, "git"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(trigger, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	session, tab := filesWorkbenchTab(t, remote, repo, "Git 上限")
	win := launchGitFixtureWindow(t, profile, "light", session, tab)
	chip := win.Find(a11y.RoleButton, "仅改动")
	notice := win.Find(a11y.RoleText, "改动太多，暂不显示改动标记")
	notice.Wait()
	chip.WaitState(a11y.Disabled)
	win.Find(a11y.RoleTreeItem, "clean.txt").Click()
	win.Find(a11y.RoleTextbox, "文件预览").Wait()
	if err := os.Remove(trigger); err != nil {
		t.Fatal(err)
	}
	win.Find(a11y.RoleButton, "刷新文件").Click()
	notice.WaitGone()
	chip.Wait()
	nonRepo := filepath.Join(profile, "outside")
	if err := os.Mkdir(nonRepo, 0700); err != nil {
		t.Fatal(err)
	}
	_, _ = filesWorkbenchTab(t, remote, nonRepo, "无仓库")
	win.Find(a11y.RoleButton, "无仓库").Click()
	win.FindContains(a11y.RoleTab, "文件 · outside").Click()
	win.Find(a11y.RoleText, "空目录").Wait()
	chip.WaitGone()
}
