package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/client"
	"github.com/tangoui/ohssh/internal/daemon"
	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/ohssh/internal/store"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ESessionWorkspace(t *testing.T) {
	root, d, direct := workspaceFixture(t)
	workspace(t, root, d, direct)
}

func workspaceFixture(t *testing.T) (string, *daemon.Daemon, *client.Client) {
	t.Helper()
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	root, err := os.MkdirTemp("", "oh-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := ipc.Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := daemon.Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	go d.Serve(listener)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := d.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	direct, err := client.Dial(t.Context(), profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(direct.Close)
	return root, d, direct
}

func workspace(t *testing.T, root string, d *daemon.Daemon, direct *client.Client) {
	app := automation.Launch(t, ".", "--data-dir", root, "--appearance", "light")
	win := app.Window("ohssh")
	button := func(name string) *automation.Locator {
		return win.Locate(automation.Query{Role: "button", Name: name, States: []string{"!disabled"}})
	}
	create := func(name string) {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		button("＋ 新建会话").Click()
		dir := win.Find(a11y.RoleTextbox, "工作目录")
		dir.SetValue(path)
		win.Find(a11y.RoleButton, "创建").Click()
		win.Find(a11y.RoleButton, name).Wait()
	}
	panes := func(n string) { win.FindContains(a11y.RoleNone, n+" 个分屏").Wait() }
	create("一期验收")
	panes("1")
	button("左右分").Click()
	panes("2")
	win.Find(a11y.RoleTextbox, "Terminal").Last().Wait()
	barControl := win.Find(a11y.RoleSeparator, "").Last()
	bar := barControl.Bounds()
	x, y := float32(bar.X+bar.W/2), float32(bar.Y+bar.H/2)
	win.Drag(x, y, x+100, y)
	if d.State().Sessions[0].Root.Ratio == .5 {
		t.Log("Tango did not deliver the drag to the divider, trying the accessibility resize action")
		barControl.SetValue("60")
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		state := d.State()
		if ratio := state.Sessions[0].Root.Ratio; ratio > .53 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("分隔条比例没有保存，树 %+v，起始分隔条 %v，当前分隔条 %+v\n%s", state.Sessions[0].Root, bar, barControl.Node(), win.Dump())
		}
		time.Sleep(20 * time.Millisecond)
	}
	button("上下分").Click()
	panes("3")
	win.Find(a11y.RoleButton, "最大化").Click()
	win.Find(a11y.RoleButton, "还原").Wait()
	if got := win.FindContains(a11y.RoleButton, "关闭分屏").Count(); got != 1 {
		t.Fatalf("最大化后有 %d 个分屏", got)
	}
	win.Find(a11y.RoleButton, "还原").Click()
	win.Press("CmdOrCtrl+1")
	if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "workspace-light.png"))
	}
	win.Locate(automation.Query{Role: "button", Name: "关闭分屏", Match: automation.MatchContains, States: []string{"!disabled"}}).First().Click()
	panes("2")
	create("第二会话")
	panes("1")
	win.Find(a11y.RoleButton, "一期验收").Click()
	panes("2")
	win.Press("CmdOrCtrl+Shift+N")
	app.WindowMatching("second window", func(info automation.WindowInfo) bool { return info.Title == "ohssh" && info.ID != win.ID() })
	app.Quit()

	var listed ipc.Result
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if err := direct.Call(ctx, ipc.Control{Op: "list"}, &listed); err != nil || len(listed.State.Sessions) != 2 {
		t.Fatalf("窗口退出后无法读取会话 %+v, %v", listed, err)
	}
	second := automation.Launch(t, ".", "--data-dir", root, "--appearance", "dark")
	dark := second.Window("ohssh")
	dark.Find(a11y.RoleButton, "一期验收").Wait()
	dark.FindContains(a11y.RoleNone, "2 个分屏").Wait()
	if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
		dark.Press("CmdOrCtrl+1")
		dark.Type("printf 'ohssh %s\\n' 'ready'")
		dark.Press("Enter")
		waitTerminalText(t, dark, "ohssh ready")
		dark.SaveScreenshot(filepath.Join(evidence, "workspace-dark.png"))
	}
}

func TestE2EReopenReplaysTerminal(t *testing.T) {
	root, _, remote := workspaceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var created ipc.Result
	command := model.Command{Kind: model.Custom, Text: `stty -echo; printf '\033[36m保留的画面\033[0m\n'; IFS= read -r line; printf '仍在运行 %s\n' "$line"; IFS= read -r _`}
	if err := remote.Call(ctx, ipc.Control{Op: "create", Dir: root, Name: "恢复验收", Command: command}, &created); err != nil {
		t.Fatal(err)
	}
	launch := func() (*automation.App, *automation.Window) {
		app := automation.Launch(t, ".", "--data-dir", root, "--session", created.SessionID)
		return app, app.Window("ohssh")
	}
	first, win := launch()
	waitTerminalText(t, win, "保留的画面")
	first.Quit()
	_, win = launch()
	waitTerminalText(t, win, "保留的画面")
	win.Press("CmdOrCtrl+1")
	win.Type("窗口重开")
	win.Press("Enter")
	waitTerminalText(t, win, "仍在运行 窗口重开")
	if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "reopened-terminal.png"))
	}
}

func waitTerminalText(t *testing.T, win *automation.Window, text string) {
	t.Helper()
	terminal := win.Find(a11y.RoleTextbox, "Terminal")
	deadline := time.Now().Add(6 * time.Second)
	for {
		if strings.Contains(terminal.Node().Value, text) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("终端未显示 %q\n%s", text, win.Dump())
		}
		time.Sleep(30 * time.Millisecond)
	}
}
