package e2e

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EAgentPickerDesign(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" {
		t.Skip("set TANGO_E2E=1")
	}
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) { testAgentPickerDesign(t, appearance) })
	}
}

func testAgentPickerDesign(t *testing.T, appearance string) {
	bin := t.TempDir()
	for name, version := range map[string]string{"claude": "2.1.333", "codex": "0.172.0", "gemini": "0.41.2", "opencode": "1.12.4", "pi": "0.30.1", "qwen": "0.9.0"} {
		data := []byte("#!/bin/sh\nif [ \"$1\" = --version ]; then echo '" + version + "'; else exec /bin/sleep 60; fi\n")
		if err := os.WriteFile(filepath.Join(bin, name), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const installer = `#!/bin/sh
set -eu
[ "$*" = 'install --global @twigpine/openclaude' ]
dir=${0%/*}
printf '#!/bin/sh\necho 1.0.0\n' > "$dir/openclaude"
/bin/chmod 700 "$dir/openclaude"
`
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(installer), 0700); err != nil {
		t.Fatal(err)
	}
	const curlFixture = `#!/bin/sh
set -eu
[ "$1" = -fsSL ] && [ "$2" = https://jcode.sh/install ] && [ "$3" = -o ] || exit 2
{
  printf 'fixture="%s"\n' "${0%/*}/jcode-exit"
  cat <<'SH'
printf 'Installing Jcode\nPreparing release files…\n'
/usr/bin/touch "$fixture.ready"
while [ ! -f "$fixture" ]; do /bin/sleep 0.1; done
exit 7
SH
} > "$4"
`
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(curlFixture), 0700); err != nil {
		t.Fatal(err)
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(goBin, filepath.Join(bin, "go")); err != nil {
		t.Fatal(err)
	}
	login := filepath.Join(bin, "zsh")
	const loginFixture = `#!/bin/sh
if [ "$1" = "-l" ] && [ "${2:-}" = "-c" ]; then
  while [ ! -f "${0%/*}/login-ready" ]; do /bin/sleep 0.1; done
fi
exec /bin/zsh -f "$@"
`
	if err := os.WriteFile(login, []byte(loginFixture), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", login)
	t.Setenv("PATH", bin+":/usr/bin:/bin:/usr/sbin:/sbin")
	profile, daemon, remote := workspaceFixture(t)
	directory := filepath.Join(t.TempDir(), "demo")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	var created ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: directory, Name: "AI 选择器", Command: model.Command{Kind: model.Shell}}, &created); err != nil {
		t.Fatal(err)
	}
	if err := remote.Call(t.Context(), ipc.Control{Op: "createTab", SessionID: created.SessionID, Command: model.Command{Kind: model.AgentTool, AgentName: agent.ID("codex")}, RememberAgent: true}, nil); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", appearance)
	win := ohttyWindow(app)
	win.Find(a11y.RoleTab, "codex · "+filepath.Base(directory)).Wait()
	open := func() {
		win.Find(a11y.RoleButton, "新建标签页选项").Click()
		win.Find(a11y.RoleTextbox, "搜索 AI 工具").WaitState(a11y.Focused)
	}
	capture := func(state string) {
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "t26-picker-"+state+"-"+appearance+".png"))
		}
	}
	open()
	panel := win.Find(a11y.RoleDialog, "新建标签页")
	search := win.Find(a11y.RoleTextbox, "搜索 AI 工具")
	win.Find(a11y.RoleText, "检测中").Wait()
	if placeholders := win.Find(a11y.RoleStatus, "Agent 检测占位").Count(); placeholders != 3 {
		t.Fatalf("loading placeholders = %d", placeholders)
	}
	if os.Getenv("OHTTY_EVIDENCE") != "" {
		// Capture the loading state after the modal's opening transition.
		time.Sleep(220 * time.Millisecond)
	}
	capture("loading")
	if err := os.WriteFile(filepath.Join(bin, "login-ready"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	recent := win.Find(a11y.RoleButton, "Codex")
	recent.WaitState(a11y.Selected)
	collapsed := win.FindContains(a11y.RoleButton, "未安装 ")
	collapsed.Wait()
	if panelBounds, inputBounds, rowBounds := panel.Bounds(), search.Bounds(), recent.Bounds(); math.Abs(float64(panelBounds.W-580)) > 3 || panelBounds.H > 495 || inputBounds.H > 46 || rowBounds.H > 38 || rowBounds.Y < inputBounds.Y+inputBounds.H {
		t.Fatalf("picker layout mismatch, panel=%+v search=%+v row=%+v", panelBounds, inputBounds, rowBounds)
	}
	if win.Find(a11y.RoleButton, "OpenClaude").Count() != 0 {
		t.Fatal("missing agent appeared in the default list")
	}
	capture("default")
	originalTop := panel.Bounds().Y
	win.Type("co")
	collapsed.WaitGone()
	recent.WaitState(a11y.Selected)
	claude := win.Find(a11y.RoleButton, "Claude Code")
	claude.Wait()
	win.Press("Down")
	claude.WaitState(a11y.Selected)
	capture("search")
	win.Press("Escape")
	panel.WaitGone()
	open()
	win.Type("openclaude")
	win.Find(a11y.RoleButton, "OpenClaude").WaitState(a11y.Selected)
	win.Find(a11y.RoleParagraph, "npm install -g @twigpine/openclaude").Wait()
	if top := panel.Bounds().Y; math.Abs(float64(top-originalTop)) > 2 || math.Abs(float64(top-70)) > 3 {
		t.Fatalf("picker moved vertically, default=%v, filtered=%v", originalTop, top)
	}
	capture("missing")
	win.Press("Enter")
	win.Find(a11y.RoleTab, "安装 OpenClaude").Wait()
	search.WaitState(a11y.Focused)
	win.Find(a11y.RoleButton, "OpenClaude").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "⏎ 安装").WaitGone()
	capture("installed")
	win.Press("Escape")
	panel.WaitGone()
	open()
	recent.WaitState(a11y.Selected)
	win.Press("Enter")
	panel.WaitGone()
	win.Find(a11y.RoleTab, "codex · "+filepath.Base(directory)+" 2").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "新建标签页").Click()
	win.Find(a11y.RoleTab, "zsh · "+filepath.Base(directory)+" 2").WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+T")
	win.Find(a11y.RoleTab, "zsh · "+filepath.Base(directory)+" 3").WaitState(a11y.Selected)
	if choice := daemon.State().Settings.AgentChoices["local"].AgentID; choice != "codex" {
		t.Fatalf("opening a default shell replaced the recent choice with %q", choice)
	}
	setNewTabAction := func(label string, mode model.NewTabAction) {
		t.Helper()
		win.Press("CmdOrCtrl+,")
		win.Find(a11y.RoleButton, "设置 通用").Click()
		win.Find(a11y.RoleButton, "新建标签（＋ / ⌘T）").Click()
		win.Find(a11y.RoleMenuItem, label).Click()
		win.Find(a11y.RoleButton, "设置 快捷键").Click()
		help := "打开 Shell 和 Agent 选择器"
		if mode == model.NewTabRepeat {
			help = "在当前主机沿用上次选择"
		}
		win.Find(a11y.RoleText, help).Wait()
		win.Find(a11y.RoleButton, "返回应用").Click()
		for deadline := time.Now().Add(5 * time.Second); daemon.State().Settings.NewTabBehavior() != mode; {
			if time.Now().After(deadline) {
				t.Fatalf("new tab mode %q did not persist", mode)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	setNewTabAction("打开选择器", model.NewTabPicker)
	win.Find(a11y.RoleButton, "新建标签页").Click()
	search.WaitState(a11y.Focused)
	win.Press("Escape")
	panel.WaitGone()
	win.Press("CmdOrCtrl+T")
	search.WaitState(a11y.Focused)
	win.Press("Escape")
	panel.WaitGone()
	setNewTabAction("沿用上次选择", model.NewTabRepeat)
	win.Find(a11y.RoleButton, "新建标签页").Click()
	win.Find(a11y.RoleTab, "codex · "+filepath.Base(directory)+" 3").WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+T")
	win.Find(a11y.RoleTab, "codex · "+filepath.Base(directory)+" 4").WaitState(a11y.Selected)
	open()
	win.Type("jcode")
	win.Find(a11y.RoleButton, "Jcode").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "⏎ 安装").Click()
	installTab := win.Find(a11y.RoleTab, "安装 Jcode")
	installTab.WaitState(a11y.Selected)
	header := win.Find(a11y.RoleGroup, "AI 工具操作顶栏")
	header.Wait()
	win.Find(a11y.RoleText, "正在安装 Jcode").Wait()
	viewTools := win.Find(a11y.RoleButton, "查看 AI 工具")
	viewTools.Wait()
	win.Find(a11y.RoleButton, "返回新建选择").Wait()
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		for deadline := time.Now().Add(5 * time.Second); ; {
			if _, err := os.Stat(filepath.Join(bin, "jcode-exit.ready")); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("Jcode installer fixture did not start")
			}
			time.Sleep(25 * time.Millisecond)
		}
		time.Sleep(180 * time.Millisecond)
		win.SaveScreenshot(filepath.Join(evidence, "install-header-"+appearance+".png"))
	}
	shell := win.Find(a11y.RoleTab, "zsh · "+filepath.Base(directory)+" 3")
	shell.Click()
	shell.WaitState(a11y.Selected)
	header.WaitGone()
	installTab.Click()
	header.Wait()
	viewTools.Click()
	win.Find(a11y.RoleButton, "设置 AI 工具").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "返回新建选择").Click()
	search.WaitState(a11y.Focused)
	win.Find(a11y.RoleButton, "Jcode").WaitState(a11y.Selected)
	win.Press("Escape")
	panel.WaitGone()
	if err := os.WriteFile(filepath.Join(bin, "jcode-exit"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	win.Find(a11y.RoleText, "失败 · 退出码 7").Wait()
	viewTools.Click()
	win.Find(a11y.RoleButton, "设置 AI 工具").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "返回新建选择").WaitGone()
	win.Find(a11y.RoleButton, "返回应用").Click()
	win.Find(a11y.RoleButton, "关闭标签 安装 Jcode").Click()
	installTab.WaitGone()
	header.WaitGone()
	app.Quit()
}
