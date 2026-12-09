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

func TestE2EAgentToolsDesign(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			bin := t.TempDir()
			goBin, err := exec.LookPath("go")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(goBin, filepath.Join(bin, "go")); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{
				"zsh":      "#!/bin/sh\nexec /bin/zsh -f \"$@\"\n",
				"codex":    "#!/bin/sh\necho 0.172.0\n",
				"claude":   "#!/bin/sh\necho 2.1.333\n",
				"opencode": "#!/bin/sh\necho 1.12.4\n",
				"brew": `#!/bin/sh
set -eu
[ "$*" = 'install block-goose-cli' ]
bin=${0%/*}
while [ ! -f "$bin/release-goose" ]; do /bin/sleep 0.1; done
printf '#!/bin/sh\necho 1.0.0\n' > "$bin/goose"
/bin/chmod 700 "$bin/goose"
`,
				"npm": `#!/bin/sh
set -eu
case "$*" in
  'install --global @twigpine/openclaude') tool=openclaude ;;
  'install --global @tencent-ai/codebuddy-code') tool=codebuddy ;;
  *) exit 1 ;;
esac
bin=${0%/*}
while [ ! -f "$bin/release-$tool" ]; do /bin/sleep 0.1; done
printf '#!/bin/sh\necho 1.0.0\n' > "$bin/$tool"
/bin/chmod 700 "$bin/$tool"
`,
			}
			for name, data := range files {
				if err := os.WriteFile(filepath.Join(bin, name), []byte(data), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("SHELL", filepath.Join(bin, "zsh"))
			t.Setenv("PATH", bin+":/usr/bin:/bin:/usr/sbin:/sbin")
			profile, _, remote := workspaceFixture(t)
			var session ipc.Result
			if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: t.TempDir(), Name: "AI 工具测试",
				Command: model.Command{Kind: model.Shell}}, &session); err != nil {
				t.Fatal(err)
			}
			app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--session", session.SessionID, "--appearance", appearance)
			win := ohttyWindow(app)
			open := func() {
				win.Press("CmdOrCtrl+,")
				win.Find(a11y.RoleButton, "设置 AI 工具").Click()
			}
			capture := func(state string) {
				if dir := os.Getenv("OHTTY_EVIDENCE"); dir != "" {
					win.SaveScreenshot(filepath.Join(dir, "t26-tools-"+state+"-"+appearance+".png"))
				}
			}
			open()
			search := win.Find(a11y.RoleTextbox, "筛选 AI 工具")
			search.Click()
			win.Type("co")
			win.Find(a11y.RoleButton, "Codex 文档").Wait()
			win.Find(a11y.RoleButton, "安装 OpenCode 2").Wait()
			capture("inventory")
			win.Find(a11y.RoleRadio, "已安装").Click()
			win.Find(a11y.RoleButton, "安装 OpenCode 2").WaitGone()
			win.Find(a11y.RoleRadio, "全部").Click()
			search.Click()
			win.Press("CmdOrCtrl+A")
			win.Type("openclaude")
			win.Find(a11y.RoleButton, "安装 OpenClaude").Click()
			dialog := win.Find(a11y.RoleDialog, "安装 OpenClaude")
			dialog.Wait()
			if win.Find(a11y.RoleTab, "安装 OpenClaude").Count() != 0 {
				t.Fatal("tool operation started before confirmation")
			}
			win.Find(a11y.RoleButton, "确认并打开终端").Click()
			win.Find(a11y.RoleTab, "安装 OpenClaude").WaitState(a11y.Selected)
			open()
			progress := win.Find(a11y.RoleButton, "查看终端 · OpenClaude")
			progress.Wait()
			capture("running")
			search.Click()
			win.Press("CmdOrCtrl+A")
			win.Type("codebuddy")
			win.Find(a11y.RoleButton, "安装 CodeBuddy").Click()
			win.Find(a11y.RoleButton, "确认并打开终端").Click()
			win.Find(a11y.RoleText, "排队中").Wait()
			capture("queued")
			if win.Find(a11y.RoleTab, "安装 CodeBuddy").Count() != 0 {
				t.Fatal("another npm command started while the shared installer was busy")
			}
			search.Click()
			win.Press("CmdOrCtrl+A")
			win.Type("goose")
			win.Find(a11y.RoleButton, "安装 Goose").Click()
			win.Find(a11y.RoleButton, "确认并打开终端").Click()
			win.Find(a11y.RoleTab, "安装 Goose").WaitState(a11y.Selected)
			open()
			search.Click()
			win.Press("CmdOrCtrl+A")
			win.Type("openclaude")
			progress.Click()
			win.Find(a11y.RoleTab, "安装 OpenClaude").WaitState(a11y.Selected)
			if err := os.WriteFile(filepath.Join(bin, "release-openclaude"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			win.Find(a11y.RoleTab, "安装 CodeBuddy").Wait()
			if err := os.WriteFile(filepath.Join(bin, "release-codebuddy"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "release-goose"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			open()
			win.Find(a11y.RoleButton, "OpenClaude 文档").Wait()
			app.Quit()
		})
	}
}
