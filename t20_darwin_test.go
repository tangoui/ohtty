package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ESessionLocalTabs(t *testing.T) {
	root, d, remote := workspaceFixture(t)
	for _, name := range []string{"project-a", "project-b"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: dir, Name: name,
			Command: model.Command{Kind: model.Shell}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	var first string
	current := func() *model.Session {
		state := d.State()
		return state.Session(first)
	}
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, ".", "--data-dir", root, "--appearance", appearance)
		win := ohsshWindow(app)
		win.Find(a11y.RoleButton, "project-a").Click()
		raw := d.State().Sessions
		first = raw[0].ID
		if appearance == "light" {
			win.Press("CmdOrCtrl+T")
			win.Find(a11y.RoleTextbox, "搜索 AI 工具").WaitState(a11y.Focused)
			win.Press("Enter")
			for deadline := time.Now().Add(5 * time.Second); len(current().Tabs) < 2; {
				if time.Now().After(deadline) {
					t.Fatal("⌘T did not create a tab")
				}
				time.Sleep(20 * time.Millisecond)
			}
			win.Find(a11y.RoleButton, "新建标签页").Click()
			for deadline := time.Now().Add(5 * time.Second); len(current().Tabs) < 3; {
				if time.Now().After(deadline) {
					t.Fatal("third tab did not open")
				}
				time.Sleep(20 * time.Millisecond)
			}
			session := current()
			for i, name := range []string{"Build", "Review", "Run"} {
				if err := remote.Call(t.Context(), ipc.Control{Op: "renameTab", SessionID: first, TabID: session.Tabs[i].ID, Name: name}, nil); err != nil {
					t.Fatal(err)
				}
			}
			win.Find(a11y.RoleTab, "Run").WaitState(a11y.Selected)
			win.Press("CmdOrCtrl+D")
		}
		win.Find(a11y.RoleTab, "Run").WaitState(a11y.Selected)
		waitTerminalPanes(t, win, 2)
		win.Find(a11y.RoleTab, "Build").Click()
		waitTerminalPanes(t, win, 1)
		win.Find(a11y.RoleTab, "Run").Click()
		waitTerminalPanes(t, win, 2)
		win.Find(a11y.RoleButton, "project-b").Click()
		win.Find(a11y.RoleTab, "Run").WaitGone()
		win.Find(a11y.RoleButton, "project-a").Click()
		win.Find(a11y.RoleTab, "Run").WaitState(a11y.Selected)
		if folded := win.Find(a11y.RoleButton, "展开 project-a"); folded.Count() != 0 {
			folded.Click()
		}
		win.Find(a11y.RoleButton, "标签页 Review").Wait()
		if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "session-tabs-"+appearance+".png"))
		}
		win.Find(a11y.RoleButton, "关闭标签 Run").Click()
		win.Find(a11y.RoleDialog, "关闭标签页？").Wait()
		win.Press("Escape")
		win.Find(a11y.RoleDialog, "关闭标签页？").WaitGone()
		app.Quit()
	}
	state := d.State()
	review := state.Session(first).Tabs[1]
	app := automation.Launch(t, ".", "--data-dir", root, "--session", first, "--pane", review.Panes[0].ID)
	win := ohsshWindow(app)
	win.Find(a11y.RoleTab, "Review").WaitState(a11y.Selected)
	win.Find(a11y.RoleTextbox, "Terminal").WaitState(a11y.Focused)
}
