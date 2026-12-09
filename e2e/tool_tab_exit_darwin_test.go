package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EToolTabExit(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) { toolTabExit(t, appearance) })
	}
}

func toolTabExit(t *testing.T, appearance string) {
	t.Helper()
	cache, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOMODCACHE", strings.TrimSpace(string(cache)))
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	bin := t.TempDir()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(goBin, filepath.Join(bin, "go")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin:/usr/sbin:/sbin")
	t.Setenv("OHTTY_FIXTURE_TOOL_BIN", bin)
	login := filepath.Join(bin, "login")
	npm := filepath.Join(bin, "npm")
	write := func(path, script string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(login, "#!/bin/sh\nif [ \"$1\" = '-l' ]; then printf '\\nohtty-login-path=%s\\n' \"${PATH%%:*}\"; else exec /bin/sh \"$@\"; fi\n")
	t.Setenv("SHELL", login)
	const installer = `#!/bin/sh
[ "$1" = install ] && [ "$2" = --global ] && [ "$3" = @twigpine/openclaude ] || exit 99
if [ ! -f "$OHTTY_FIXTURE_TOOL_BIN/attempt" ]; then
	printf failed > "$OHTTY_FIXTURE_TOOL_BIN/attempt"
	printf 'FAKE-INSTALL-FAILED\n'
	exit 7
fi
printf '#!/bin/sh\nprintf "FAKE-AGENT-OPENED\\n"\nread answer\n' > "$OHTTY_FIXTURE_TOOL_BIN/openclaude"
/bin/chmod +x "$OHTTY_FIXTURE_TOOL_BIN/openclaude"
printf 'FAKE-INSTALL-SUCCEEDED\n'
`
	write(npm, installer)
	profile, d, remote := workspaceFixture(t)
	var original ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: fakeHome, Name: "Tool tab fixture", Command: model.Command{Kind: model.Shell}}, &original); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", appearance)
	win := ohttyWindow(app)
	button := func(name string) *automation.Locator { return win.Find(a11y.RoleButton, name) }
	label := func(name string) *automation.Locator { return win.Find(a11y.RoleText, name) }
	capture := func(stage string) {
		if dir := os.Getenv("OHTTY_EVIDENCE"); dir != "" {
			win.SaveScreenshot(filepath.Join(dir, "t51-"+stage+"-"+appearance+".png"))
		}
	}

	win.Press("CmdOrCtrl+,")
	button("设置 AI 工具").Click()
	win.Find(a11y.RoleTextbox, "筛选 AI 工具").Click()
	win.Type("openclaude")
	button("安装 OpenClaude").Click()
	button("确认并打开终端").Click()
	waitTerminalText(t, win, "FAKE-INSTALL-FAILED")
	label("失败 · 退出码 7").Wait()
	button("查看 AI 工具").Wait()
	if button("在原目录重新启动").Exists() || button("打开 OpenClaude").Exists() {
		t.Fatal("failed tool tab offers restart or open")
	}
	capture("failed")
	session := func() *model.Session {
		state := d.State()
		return state.Session(original.SessionID)
	}
	failed := session()
	toolTabID := failed.ActiveTab

	button("重试").Click()
	confirm := button("确认并在此标签重试")
	confirm.Wait()
	capture("preview")
	button("取消").Click()
	confirm.WaitGone()
	if again := session(); again.Tab(toolTabID).Panes[0].ExitCode != 7 || len(again.Tabs) != len(failed.Tabs) {
		t.Fatal("cancel changed the exited operation")
	}

	button("重试").Click()
	confirm.Wait()
	write(npm, installer+"# changed after approval was requested\n")
	confirm.Click()
	toast := win.Find(a11y.RoleAlert, "操作错误")
	if bounds := toast.Bounds(); bounds.Y > 80 || bounds.X < 250 {
		t.Fatalf("error toast is not at the top right: %+v", bounds)
	}
	if os.Getenv("OHTTY_EVIDENCE") != "" {
		// The accessibility node appears before the notification has faded in.
		time.Sleep(400 * time.Millisecond)
		capture("error")
	}
	if appearance == "light" {
		button("关闭").Click()
	}
	toast.WaitGone()

	button("重试").Click()
	confirm.Click()
	waitTerminalText(t, win, "FAKE-INSTALL-SUCCEEDED")
	label("安装完成").Wait()
	retried := session()
	if retried.ActiveTab != toolTabID || len(retried.Tabs) != len(failed.Tabs) || retried.Tab(toolTabID).Panes[0].ExitCode != 0 {
		t.Fatalf("retry did not succeed in original tab: %+v", retried)
	}
	if button("在原目录重新启动").Exists() || button("重试").Exists() {
		t.Fatal("successful tool tab offers restart or retry")
	}
	capture("success")
	button("打开 OpenClaude").Click()
	waitTerminalText(t, win, "FAKE-AGENT-OPENED")
	opened := session()
	if opened.ActiveTab == toolTabID || len(opened.Tabs) != len(retried.Tabs)+1 {
		t.Fatal("open tool did not create a new terminal tab")
	}
	toolTab := win.Find(a11y.RoleTab, "安装 OpenClaude")
	toolTab.Click()
	win.Locate(automation.Query{Role: "button", Name: "关闭标签", States: []string{"!disabled"}}).Click()
	toolTab.WaitGone()
}
