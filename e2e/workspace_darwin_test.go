package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

// Go runs these tests from the e2e package directory.
const repositoryRoot = ".."

func TestE2ESessionWorkspace(t *testing.T) {
	root, d, direct := workspaceFixture(t)
	workspace(t, root, d, direct)
}

func ohttyWindow(app *automation.App) *automation.Window {
	return app.WindowMatching("ohtty", func(info automation.WindowInfo) bool {
		return info.Title == "ohtty" || strings.HasPrefix(info.Title, "ohtty · ")
	})
}

func workspaceFixture(t *testing.T) (string, *daemon.Daemon, *client.Client) {
	t.Helper()
	return workspaceFixtureWithState(t, nil)
}

func workspaceFixtureWithState(t *testing.T, seed func(string) model.State) (string, *daemon.Daemon, *client.Client) {
	t.Helper()
	return workspaceFixtureWithDaemon(t, seed, func(db *store.Store, _ ipc.Profile) (*daemon.Daemon, error) {
		return daemon.Open(db, nil)
	})
}

func workspaceFixtureWithDaemon(t *testing.T, seed func(string) model.State, open func(*store.Store, ipc.Profile) (*daemon.Daemon, error)) (string, *daemon.Daemon, *client.Client) {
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
	state := model.NewState()
	if seed != nil {
		state = seed(root)
	}
	if state.Settings.Language == i18n.System {
		state.Settings.Language = i18n.Chinese
	}
	if err := db.Save(state); err != nil {
		t.Fatal(err)
	}
	d, err := open(db, profile)
	if err != nil {
		t.Fatal(err)
	}
	d.EnableDesktopFixture()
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
	dir := filepath.Join(root, "一期验收")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	settings := d.State().Settings
	settings.DefaultDir = dir
	if err := d.SetSettings(settings); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", "light")
	win := ohttyWindow(app)
	button := func(name string) *automation.Locator {
		return win.Locate(automation.Query{Role: "button", Name: name, States: []string{"!disabled"}})
	}
	create := func(name string) {
		button("＋ 新建会话").Click()
		win.Find(a11y.RoleTextbox, "搜索 AI 工具").WaitState(a11y.Focused)
		win.Press("Enter")
		win.FindRegexp(a11y.RoleButton, name).WaitState(a11y.Selected)
		if win.Find(a11y.RoleDialog, "新建会话").Count() != 0 {
			t.Fatal("picker stayed open after creating the session")
		}
	}
	panes := func(n int) { waitTerminalPanes(t, win, n) }
	first := `^一期验收 · [^·]+$`
	create(first)
	panes(1)
	win.Press("CmdOrCtrl+D")
	panes(2)
	win.Find(a11y.RoleTextbox, "Terminal").Last().Wait()
	barControl := win.Find(a11y.RoleSeparator, "").Last()
	bar := barControl.Bounds()
	x, y := float32(bar.X+bar.W/2), float32(bar.Y+bar.H/2)
	win.Drag(x, y, x+100, y)
	for until := time.Now().Add(250 * time.Millisecond); d.State().Sessions[0].Root.Ratio == .5 && time.Now().Before(until); {
		time.Sleep(10 * time.Millisecond)
	}
	if d.State().Sessions[0].Root.Ratio == .5 {
		t.Log("Tango did not deliver the drag to the divider, trying the accessibility resize action")
		win.Find(a11y.RoleSeparator, "").Last().SetValue("60")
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
	win.Press("CmdOrCtrl+Shift+D")
	panes(3)
	win.Press("CmdOrCtrl+Shift+Enter")
	panes(1)
	if got := win.FindContains(a11y.RoleButton, "聚焦分屏").Count(); got != 0 {
		t.Fatalf("最大化后仍有 %d 个标题", got)
	}
	win.Press("CmdOrCtrl+Shift+Enter")
	win.Press("CmdOrCtrl+1")
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "workspace-light.png"))
	}
	win.Press("CmdOrCtrl+W")
	win.Find(a11y.RoleDialog, "关闭分屏？").Wait()
	win.Find(a11y.RoleButton, "关闭分屏").Click()
	panes(2)
	create(`^一期验收 · .+ · #2$`)
	panes(1)
	win.FindRegexp(a11y.RoleButton, first).Click()
	panes(2)
	win.Press("CmdOrCtrl+Shift+N")
	app.WindowMatching("second window", func(info automation.WindowInfo) bool {
		return strings.HasPrefix(info.Title, "ohtty") && info.ID != win.ID()
	})
	app.Quit()

	var listed ipc.Result
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if err := direct.Call(ctx, ipc.Control{Op: "list"}, &listed); err != nil || len(listed.State.Sessions) != 2 {
		t.Fatalf("窗口退出后无法读取会话 %+v, %v", listed, err)
	}
	second := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", "dark")
	dark := ohttyWindow(second)
	dark.FindRegexp(a11y.RoleButton, first).Wait()
	waitTerminalPanes(t, dark, 2)
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		dark.FindRegexp(a11y.RoleButton, first).Click()
		dark.Type("printf 'ohtty %s\\n' 'ready'")
		dark.Press("Enter")
		waitTerminalText(t, dark, "ohtty ready")
		dark.SaveScreenshot(filepath.Join(evidence, "workspace-dark.png"))
	}
}

func waitTerminalPanes(t *testing.T, window *automation.Window, count int) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	locator := window.Find(a11y.RoleTextbox, "Terminal")
	for {
		if got := locator.Count(); got == count {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("want %d terminal panes\n%s", count, window.Dump())
		}
		time.Sleep(30 * time.Millisecond)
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
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", created.SessionID)
		return app, ohttyWindow(app)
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
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "reopened-terminal.png"))
	}
}

func TestE2EAutomaticSessionTitleFollowsDirectory(t *testing.T) {
	profile, _, remote := workspaceFixture(t)
	first := filepath.Join(profile, "first")
	second := filepath.Join(profile, "second")
	for _, dir := range []string{first, second} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var result ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: first,
		Command: model.Command{Kind: model.Shell}}, &result); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--session", result.SessionID)
	win := ohttyWindow(app)
	win.FindContains(a11y.RoleButton, "first · ").WaitState(a11y.Selected)
	stream, err := remote.Attach(t.Context(), result.PaneID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	change := func(dir string) {
		t.Helper()
		quoted := "'" + strings.ReplaceAll(dir, "'", "'\\''") + "'"
		if _, err := stream.Write([]byte("cd " + quoted + "\n")); err != nil {
			t.Fatal(err)
		}
		app.WindowMatching("current directory", func(info automation.WindowInfo) bool {
			return info.ID == win.ID() && strings.HasSuffix(info.Title, "/"+filepath.Base(dir))
		})
	}
	change(second)
	win.FindContains(a11y.RoleButton, "second · ").WaitState(a11y.Selected)
	win.FindContains(a11y.RoleTab, " · second").WaitState(a11y.Selected)
	if err := remote.Call(t.Context(), ipc.Control{Op: "renameSession", SessionID: result.SessionID, Name: "自定义名称"}, nil); err != nil {
		t.Fatal(err)
	}
	change(first)
	win.Find(a11y.RoleButton, "自定义名称").WaitState(a11y.Selected)
	win.FindContains(a11y.RoleTab, " · first").WaitState(a11y.Selected)
	app.WindowMatching("manual session name and current directory", func(info automation.WindowInfo) bool {
		return info.ID == win.ID() && strings.Contains(info.Title, " · 自定义名称 · ") && strings.HasSuffix(info.Title, "/first")
	})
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
