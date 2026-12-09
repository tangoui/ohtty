package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EGitLayout(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	cache, err := exec.Command("go", "env", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	modCache, buildCache, _ := strings.Cut(strings.TrimSpace(string(cache)), "\n")
	t.Setenv("GOMODCACHE", modCache)
	t.Setenv("GOCACHE", buildCache)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("TANGO_LAUNCH_BACKGROUND", "0")
	isolateGitWorkbenchTools(t)
	root, _, remote := workspaceFixture(t)
	project := filepath.Join(home, "projects")
	repo := filepath.Join(project, "kkdesk")
	longBranch := "feature/a-deliberately-long-branch-name-for-layout"
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(dir, name, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"funadmin", "kkdesk", "mincode-tango", "ohtty"} {
		dir := filepath.Join(project, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		branch := "main"
		if name == "mincode-tango" {
			branch = longBranch
		}
		git(dir, "init", "-b", branch)
		git(dir, "config", "user.name", "Fixture")
		git(dir, "config", "user.email", "fixture@example.invalid")
		git(dir, "config", "commit.gpgSign", "false")
		git(dir, "commit", "--allow-empty", "-m", "Initial commit")
	}
	write(filepath.Join(project, "mincode-tango"), "modified.txt", "untracked\n")
	git(filepath.Join(project, "ohtty"), "worktree", "add", "-b", "review", filepath.Join(project, "ohtty-review"))

	const (
		diffFile  = "agent_tools.go"
		firstFile = "accessibility_context_menu_with_a_long_filename_test.go"
		subject   = "Refine sidebar context menu actions and cover the complete history and file navigation"
	)
	for i := range 35 {
		write(repo, "history.txt", fmt.Sprintln(i))
		git(repo, "add", "history.txt")
		git(repo, "commit", "-m", fmt.Sprintf("Earlier commit %02d", i))
	}
	write(repo, ".gitattributes", "*.go diff=golang\n")
	source := "package demo\n\nfunc reviewLayoutWithAReallyLongFunctionName(sessionName, workspacePath, configurationDirectory, selectedRevision, activeRepository string) string {\n"
	for i := range 116 {
		source += fmt.Sprintf("\t// Context line %03d to show hidden unchanged lines in both panes.\n", i)
	}
	source += "\treturn \"before\"\n}\n"
	write(repo, diffFile, source)
	git(repo, "add", ".")
	git(repo, "commit", "-m", "Add fixture for comparing two revisions with hidden unchanged context")
	write(repo, diffFile, strings.Replace(source, "\"before\"", "\"after\"", 1))
	write(repo, firstFile, strings.Repeat("// Menu test\n", 126))
	for i := range 19 {
		write(repo, fmt.Sprintf("layout_%02d.go", i), strings.Repeat("// Layout fixture\n", 37+i))
	}
	git(repo, "add", ".")
	git(repo, "commit", "-m", subject)
	for i, title := range []string{
		"Keep the complete selected revision visible during long history navigation",
		"Refresh repository discovery when returning to a project directory",
	} {
		write(repo, "history.txt", fmt.Sprintln(i))
		git(repo, "add", "history.txt")
		git(repo, "commit", "-m", title)
	}

	var created ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: project, Name: "Git 布局验收", Command: model.Command{Kind: model.Shell}}, &created); err != nil {
		t.Fatal(err)
	}
	var gitTab ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "openInspectionTab", SessionID: created.SessionID,
		TabKind: model.GitTab, Inspect: ipc.InspectionRequest{UseSessionDir: true}}, &gitTab); err != nil {
		t.Fatal(err)
	}
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			win := launchGitFixtureWindow(t, root, appearance, created.SessionID, gitTab.TabID)
			capture := func(scene string) {
				if dir := os.Getenv("OHTTY_T63_EVIDENCE"); dir != "" {
					win.SaveScreenshot(filepath.Join(dir, scene+"-"+appearance+".png"))
				}
			}
			win.Find(a11y.RoleTab, "Git · projects").Click()
			win.Find(a11y.RoleButton, "工作树 · ohtty").Click()
			child := win.Find(a11y.RoleButton, "ohtty-review").Bounds()
			win.Find(a11y.RoleButton, "工作树 · kkdesk").Click()
			empty := win.Find(a11y.RoleText, "没有其他工作树").Bounds()
			win.Move(4, 4)
			capture("discovery")
			if empty.X < child.X+32 {
				t.Errorf("empty worktree label is not indented: label %+v, worktree row %+v", empty, child)
			}
			win.Find(a11y.RoleButton, "kkdesk").Click()
			win.Find(a11y.RoleRadio, "历史").Click()
			history := win.Find(a11y.RoleButton, "提交历史")
			commit := win.Find(a11y.RoleButton, subject)
			win.Find(a11y.RoleButton, "加载更多提交").Wait()
			commit.Click()
			summary := win.Find(a11y.RoleText, "21 个文件").Bounds()
			win.Move(4, 4)
			capture("commit")
			assertBelow := func(upper, lower *automation.Locator) {
				t.Helper()
				a, b := upper.Node(), lower.Node()
				if a.Bounds.Y+a.Bounds.H > b.Bounds.Y+1 {
					t.Errorf("%q overlaps %q: %+v and %+v", a.Name, b.Name, a.Bounds, b.Bounds)
				}
			}
			assertBelow(win.Find(a11y.RoleButton, "刷新 Git"), history)
			assertBelow(history, commit)
			assertBelow(commit, win.Find(a11y.RoleButton, "commit A "+firstFile))
			fileButton := win.Find(a11y.RoleButton, firstFile)
			assertBelow(win.Find(a11y.RoleText, "21 个文件"), fileButton)
			first := fileButton.Bounds()
			second := win.Find(a11y.RoleButton, diffFile).Bounds()
			if first.X != second.X || first.W != second.W {
				t.Errorf("file actions have different columns: %+v and %+v", first, second)
			}
			findCount := func(label string, y float32) a11y.Rect {
				t.Helper()
				for _, node := range win.Nodes() {
					b := node.Bounds
					if node.Role == a11y.RoleText && node.Name == label && b.X >= summary.X && b.Y+b.H > y && b.Y <= y {
						return b
					}
				}
				t.Fatalf("missing detail count %q at y=%v", label, y)
				return a11y.Rect{}
			}
			total := findCount("+1001", summary.Y+summary.H/2)
			if total.X < summary.X+summary.W+6 {
				t.Errorf("summary and total touch: %+v and %+v", summary, total)
			}
			added := findCount("+126", first.Y+first.H/2)
			removed := findCount("−0", first.Y+first.H/2)
			secondAdded := findCount("+1", second.Y+second.H/2)
			if added.W < 30 || added.X != secondAdded.X || added.W != secondAdded.W ||
				added.X < first.X+first.W+4 || removed.X < added.X+added.W+4 {
				t.Errorf("file count columns overlap or shift: file %+v, added %+v, removed %+v, next added %+v", first, added, removed, secondAdded)
			}
			win.Find(a11y.RoleRadio, "并排").Click()
			win.Find(a11y.RoleButton, "commit M "+diffFile).Click()
			win.Find(a11y.RoleGroup, "Git 差异").WaitState(a11y.ReadOnly)
			win.Move(4, 4)
			capture("diff")
			hunk := win.FindContains(a11y.RoleButton, "@@ -")
			editor := win.Find(a11y.RoleGroup, "Git 差异")
			assertBelow(hunk, editor)
			previous := win.Find(a11y.RoleButton, "上一处差异").Bounds()
			next := win.Find(a11y.RoleButton, "下一处差异").Bounds()
			header := hunk.Bounds()
			if header.X < previous.X+previous.W+4 || next.X < header.X+header.W+4 || header.W <= 0 {
				t.Errorf("hunk title is outside its controls: previous %+v, title %+v, next %+v", previous, header, next)
			}
			win.Press("CmdOrCtrl+Shift+[")
			win.Find(a11y.RoleTab, "Git · projects").WaitState(a11y.Selected)
			terminal := win.Find(a11y.RoleTab, "zsh · projects")
			terminal.ClickPointer()
			terminal.WaitState(a11y.Selected)
			win.Find(a11y.RoleTextbox, "Terminal").Wait()
		})
	}
}
