package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ETypedWorkspaceTabs(t *testing.T) {
	profile, d, remote := workspaceFixture(t)
	repo := filepath.Join(t.TempDir(), "project")
	nested := filepath.Join(repo, "code")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", repo, "init", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(nested, "draft.md"), []byte("draft\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var created ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: repo, Name: "类型验收",
		Command: model.Command{Kind: model.Shell}}, &created); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", "light")
	win := ohttyWindow(app)
	win.Find(a11y.RoleTextbox, "Terminal").WaitState(a11y.Focused)
	win.Press("CmdOrCtrl+T")
	win.Find(a11y.RoleTab, "zsh · project 2").WaitState(a11y.Selected)
	win.Find(a11y.RoleTextbox, "Terminal").WaitState(a11y.Focused)
	win.Type("cd '" + nested + "'")
	win.Press("Enter")
	win.Find(a11y.RoleTab, "zsh · code").WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+Shift+E")
	win.Find(a11y.RoleTab, "文件 · code").WaitState(a11y.Selected)
	win.Find(a11y.RoleTreeItem, "draft.md").Wait()
	win.Press("CmdOrCtrl+Shift+G")
	win.Find(a11y.RoleTab, "Git · main").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "untracked ? draft.md").Wait()
	win.Press("CmdOrCtrl+1")
	win.Find(a11y.RoleTab, "zsh · project").WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+Shift+G")
	win.Find(a11y.RoleTab, "Git · main").WaitState(a11y.Selected)
	state := d.State()
	session := state.Session(created.SessionID)
	if len(session.Tabs) != 4 || session.Tabs[2].Kind != model.FilesTab || session.Tabs[3].Kind != model.GitTab {
		t.Fatalf("expected 2 terminal tabs, 1 file tab, 1 reused Git tab: %+v", session.Tabs)
	}
	if win.Find(a11y.RoleTab, "Git · main").Node().Description != "1 项改动" {
		t.Fatal("Git tab did not show its change count")
	}
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "session-kinds-light.png"))
	}
	app.Quit()
	app = automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", "dark")
	win = ohttyWindow(app)
	win.Find(a11y.RoleTab, "Git · main").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "untracked ? draft.md").Wait()
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "session-kinds-dark.png"))
	}
	win.Press("CmdOrCtrl+W")
	win.Find(a11y.RoleTab, "Git · main").WaitGone()
	win.Find(a11y.RoleTab, "文件 · code").WaitState(a11y.Selected)
	win.Find(a11y.RoleTreeItem, "draft.md").Wait()
}
