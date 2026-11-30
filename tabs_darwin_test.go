package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ESessionTreeAndTabs(t *testing.T) {
	root, d, remote := workspaceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	binary := filepath.Join(root, "ohssh-hook")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build hook command: %v\n%s", err, out)
	}
	launch := func(appearance string) (*automation.App, *automation.Window) {
		app := automation.Launch(t, ".", "--data-dir", root, "--appearance", appearance)
		return app, app.Window("ohssh")
	}
	app, win := launch("light")
	create := func(name string) {
		t.Helper()
		win.Find(a11y.RoleButton, "＋ 新建会话").Click()
		win.Find(a11y.RoleTextbox, "工作目录").SetValue(root)
		win.Find(a11y.RoleTextbox, "会话名称").SetValue(name)
		win.Find(a11y.RoleButton, "创建").Click()
		win.Find(a11y.RoleTab, name).WaitState(a11y.Selected)
	}
	for _, name := range []string{"发布终端", "日志分析", "代码审查"} {
		create(name)
	}
	win.Find(a11y.RoleButton, "关闭标签 代码审查").Click()
	win.Find(a11y.RoleTab, "代码审查").WaitGone()
	win.Find(a11y.RoleTab, "日志分析").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "代码审查").Wait()
	if sessions := d.State().Sessions; len(sessions) != 3 || sessions[2].Panes[0].Status != model.Running {
		t.Fatalf("close tab changed daemon sessions: %+v", sessions)
	}
	win.Find(a11y.RoleButton, "代码审查").Click()
	win.Find(a11y.RoleTab, "代码审查").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "左右分").Click()
	win.FindContains(a11y.RoleNone, "2 个分屏").Wait()
	win.Find(a11y.RoleTab, "终端").WaitState(a11y.Selected)
	win.Find(a11y.RoleTab, "文件").WaitState(a11y.Disabled)
	win.Find(a11y.RoleTab, "Git").WaitState(a11y.Disabled)
	win.Find(a11y.RoleButton, "设置").Click()
	win.Find(a11y.RoleDialog, "提醒设置").Wait()
	win.Find(a11y.RoleButton, "检查钩子健康").Wait()
	win.Press("Escape")
	win.Find(a11y.RoleDialog, "提醒设置").WaitGone()
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	for _, session := range d.State().Sessions {
		if session.Name != "代码审查" {
			continue
		}
		for i, leaf := range session.Root.Leaves() {
			directory := filepath.Join(root, []string{"api", "worker"}[i])
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
			pane, err := remote.Attach(ctx, leaf, true)
			if err != nil {
				t.Fatal(err)
			}
			defer pane.Close()
			if _, err := pane.Write([]byte("cd " + quote(directory) + "\n")); err != nil {
				t.Fatal(err)
			}
		}
	}
	win.Find(a11y.RoleButton, "分屏 zsh · api").Wait()
	win.Find(a11y.RoleButton, "分屏 zsh · worker").Wait()
	win.Find(a11y.RoleButton, "折叠 代码审查").Click()
	win.Find(a11y.RoleButton, "分屏 zsh · api").WaitGone()
	win.Find(a11y.RoleButton, "展开 代码审查").Click()
	win.Find(a11y.RoleButton, "分屏 zsh · worker").Click()
	win.Find(a11y.RoleTextbox, "Terminal").Last().WaitState(a11y.Focused)
	win.Press("CmdOrCtrl+1")
	win.Find(a11y.RoleTab, "发布终端").WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+Shift+BracketRight")
	win.Find(a11y.RoleTab, "日志分析").WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+Shift+BracketLeft")
	win.Find(a11y.RoleTab, "发布终端").WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+3")
	win.Find(a11y.RoleTab, "代码审查").WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+Alt+1")
	win.Find(a11y.RoleTextbox, "Terminal").First().WaitState(a11y.Focused)
	win.Press("CmdOrCtrl+B")
	win.Find(a11y.RoleButton, "展开侧栏").Wait()
	win.Press("CmdOrCtrl+B")
	win.Find(a11y.RoleButton, "折叠侧栏").Wait()
	var hookPane string
	for _, session := range d.State().Sessions {
		if session.Name == "日志分析" {
			hookPane = session.Panes[0].ID
		}
	}
	stream, err := remote.Attach(ctx, hookPane, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := stream.Write([]byte("printf '%s' '" + `{"hook_event_name":"Notification","notification_type":"permission_prompt","message":"运行只读检查？"}` + "' | " + quote(binary) + " notify claude\n")); err != nil {
		t.Fatal(err)
	}
	win.FindContains(a11y.RoleNone, "需要处理 · 1").Wait()
	if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "phase2-tabs-light.png"))
	}
	app.Quit()
	app, win = launch("dark")
	win.Find(a11y.RoleTab, "代码审查").WaitState(a11y.Selected)
	for _, name := range []string{"发布终端", "日志分析", "代码审查"} {
		win.Find(a11y.RoleTab, name).Wait()
	}
	win.Find(a11y.RoleButton, "折叠 代码审查").Wait()
	win.FindContains(a11y.RoleNone, "需要处理 · 1").Wait()
	if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "phase2-tabs-dark.png"))
	}
	win.Press("CmdOrCtrl+W")
	win.FindContains(a11y.RoleNone, "1 个分屏").Wait()
	win.Press("CmdOrCtrl+W")
	win.Find(a11y.RoleDialog, "关闭会话？").Wait()
	win.Press("Escape")
	win.Find(a11y.RoleDialog, "关闭会话？").WaitGone()
	win.Press("CmdOrCtrl+Shift+W")
	win.Find(a11y.RoleTab, "代码审查").WaitGone()
	win.Find(a11y.RoleButton, "代码审查").Wait()
	app.Quit()
}
