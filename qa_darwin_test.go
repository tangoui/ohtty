package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ETerminalFindAndPaneTitles(t *testing.T) {
	profile, _, remote := workspaceFixture(t)
	dir := t.TempDir()
	var created ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: dir, Name: "Search fixture",
		Command: model.Command{Kind: model.Custom, Text: "clear; printf 'OHSSH-FIND\\nOHSSH-FIND\\n'; exec sleep 60"}}, &created); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, ".", "--data-dir", profile)
	win := ohsshWindow(app)
	waitTerminalText(t, win, "OHSSH-FIND")
	win.Press("CmdOrCtrl+F")
	field := win.Find(a11y.RoleTextbox, "查找终端输出")
	field.WaitState(a11y.Focused)
	win.Type("OHSSH-FIND")
	win.Find(a11y.RoleText, "1 / 2").Wait()
	win.Press("Enter")
	win.Find(a11y.RoleText, "2 / 2").Wait()
	win.Press("Shift+Enter")
	win.Find(a11y.RoleText, "1 / 2").Wait()
	win.Press("Escape")
	field.WaitGone()
	win.Find(a11y.RoleTextbox, "Terminal").WaitState(a11y.Focused)

	win.Press("CmdOrCtrl+T")
	win.Find(a11y.RoleTextbox, "搜索 AI 工具").WaitState(a11y.Focused)
	win.Press("Enter")
	win.Find(a11y.RoleTab, "zsh · "+filepath.Base(dir)).WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+D")
	waitTerminalPanes(t, win, 2)
	win.Find(a11y.RoleButton, "展开 Search fixture").Click()
	for n := 1; n <= 2; n++ {
		title := fmt.Sprintf("zsh · %s %d", filepath.Base(dir), n)
		win.Find(a11y.RoleButton, "聚焦分屏 "+title).Wait()
		win.Find(a11y.RoleButton, "分屏 "+title).Wait()
	}
}

func TestE2EGitInspectionDirectory(t *testing.T) {
	profile, _, remote := workspaceFixture(t)
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", repo, "init", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, "nested", "draft.txt"), []byte("followed root\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var created ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: dir, Command: model.Command{Kind: model.Shell}}, &created); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, ".", "--data-dir", profile)
	win := ohsshWindow(app)
	win.Find(a11y.RoleTextbox, "Terminal").WaitState(a11y.Focused)
	win.Type("cd '" + filepath.Join(repo, "nested") + "'")
	win.Press("Enter")
	win.FindContains(a11y.RoleButton, "nested · ").Wait()
	win.Press("CmdOrCtrl+Shift+G")
	row := win.Find(a11y.RoleButton, "untracked ? nested/draft.txt")
	row.Wait()
	b := row.Bounds()
	win.RightClick(float32(b.X+b.W/2), float32(b.Y+b.H/2))
	win.Find(a11y.RoleMenuItem, "在文件页定位").Click()
	win.Find(a11y.RoleTreeItem, "draft.txt").WaitState(a11y.Selected)
}
