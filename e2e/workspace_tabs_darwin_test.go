package e2e

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EProjectGroups(t *testing.T) {
	root, daemon, remote := workspaceFixture(t)
	dir := filepath.Join(root, "workspace")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var session ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: dir, Name: "项目会话", Command: model.Command{Kind: model.Shell}}, &session); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", "light")
	win := ohttyWindow(app)
	win.Find(a11y.RoleButton, "分组 Workspace").Wait()
	win.Find(a11y.RoleButton, "新建会话选项").Click()
	win.Find(a11y.RoleMenuItem, "新建分组…").Click()
	win.Find(a11y.RoleTextbox, "新分组名称").SetValue("自定义组")
	win.Find(a11y.RoleButton, "创建").Click()
	win.Find(a11y.RoleDialog, "新建分组").WaitGone()
	group := win.Find(a11y.RoleButton, "分组 自定义组")
	group.Wait()
	from := win.Find(a11y.RoleButton, "项目会话").Bounds()
	to := group.Bounds()
	win.Drag(float32(from.X+from.W/2), float32(from.Y+from.H/2), float32(to.X+to.W/2), float32(to.Y+to.H/2))
	for deadline := time.Now().Add(4 * time.Second); ; {
		state := daemon.State()
		entry := state.Session(session.SessionID)
		if g := state.Group(entry.GroupID); g != nil && g.Name == "自定义组" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session not moved by drag: %+v", entry)
		}
		time.Sleep(20 * time.Millisecond)
	}
	to = group.Bounds()
	win.RightClick(float32(to.X+24), float32(to.Y+to.H/2))
	win.Find(a11y.RoleMenuItem, "重命名分组").Wait()
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "project-group-menu.png"))
	}
	win.Find(a11y.RoleMenuItem, "重命名分组").Click()
	field := win.Find(a11y.RoleTextbox, "分组名称")
	field.SetValue("评审")
	win.Press("Enter")
	group = win.Find(a11y.RoleButton, "分组 评审")
	group.Wait()
	to = group.Bounds()
	win.RightClick(float32(to.X+24), float32(to.Y+to.H/2))
	win.Find(a11y.RoleMenuItem, "上移").Click()
	for deadline := time.Now().Add(4 * time.Second); ; {
		state := daemon.State()
		if state.Groups[0].Name == "评审" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("group was not reordered: %+v", state.Groups)
		}
		time.Sleep(20 * time.Millisecond)
	}
	to = group.Bounds()
	win.RightClick(float32(to.X+24), float32(to.Y+to.H/2))
	win.Find(a11y.RoleMenuItem, "删除分组").Click()
	win.Find(a11y.RoleDialog, "删除分组？").Wait()
	win.Find(a11y.RoleButton, "删除").Click()
	win.Find(a11y.RoleButton, "分组 未分组").Wait()
	state := daemon.State()
	if got := state.Session(session.SessionID).GroupID; got != model.Ungrouped {
		t.Fatalf("expected ungrouped, got %q", got)
	}
}
