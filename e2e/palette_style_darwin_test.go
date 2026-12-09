package e2e

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EPaletteStyle(t *testing.T) {
	for _, lang := range []struct {
		language                                                      i18n.Language
		quick, command, recent, modified, empty, actions, tabs, agent string
	}{
		{i18n.English, "Quick open files", "Command palette", "Recently opened", "Recently modified", "No matching files", "Actions", "Tabs", "New Claude Code"},
		{i18n.Chinese, "快速打开文件", "命令面板", "最近打开", "最近修改", "没有匹配的文件", "操作", "标签页", "新建 Claude Code"},
	} {
		for _, appearance := range []string{"light", "dark"} {
			t.Run(string(lang.language)+"-"+appearance, func(t *testing.T) {
				profile, _, remote := workspaceFixtureWithState(t, func(string) model.State {
					state := model.NewState()
					state.Settings.Language = lang.language
					state.SSHHosts = []model.SSHHost{{ID: "staging", Name: "Staging", Host: "staging.example.invalid", User: "demo", Port: 22, Auth: "agent"}}
					return state
				})
				home := t.TempDir()
				dir := filepath.Join(home, "Projects", "palette-demo")
				for i, name := range []string{"package.json", "README.md", "go.mod", "Makefile", "ui/theme.css", "internal/workbench/editor/config/配置Panel.go", "docs/shortcuts.md"} {
					file := filepath.Join(dir, name)
					if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(file, []byte("Palette fixture\n"), 0600); err != nil {
						t.Fatal(err)
					}
					stamp := time.Unix(int64(1000+i), 0)
					if err := os.Chtimes(file, stamp, stamp); err != nil {
						t.Fatal(err)
					}
				}
				if err := remote.Call(t.Context(), ipc.Control{
					Op: "create", Dir: dir, Name: "Palette fixture", Command: model.Command{Kind: model.Shell},
				}, nil); err != nil {
					t.Fatal(err)
				}
				app := automation.LaunchOptions(t, repositoryRoot, automation.Options{
					Args: []string{"--data-dir", profile, "--appearance", appearance},
					Env:  []string{"HOME=" + home},
				})
				win := ohttyWindow(app)
				shot := func(name string) {
					if evidence := os.Getenv("OHTTY_PALETTE_EVIDENCE"); evidence != "" {
						// Screenshot captures the last painted frame, which may still be fading in.
						time.Sleep(350 * time.Millisecond)
						win.SaveScreenshot(filepath.Join(evidence, name+"-"+string(lang.language)+"-"+appearance+".png"))
					}
				}
				win.Find(a11y.RoleButton, "Palette fixture").Click()
				win.Press("CmdOrCtrl+Shift+E")
				win.Find(a11y.RoleTreeItem, "README.md").Wait()
				quick := win.Find(a11y.RoleDialog, lang.quick)
				box := win.Find(a11y.RoleTextbox, lang.quick)
				openQuick := func() {
					win.Press("CmdOrCtrl+P")
					box.WaitState(a11y.Focused)
				}
				openQuick()
				win.Find(a11y.RoleGroup, lang.modified).Wait()
				win.Find(a11y.RoleButton, "Makefile").WaitState(a11y.Selected)
				win.Press("Down")
				win.Find(a11y.RoleButton, "go.mod").WaitState(a11y.Selected)
				win.Press("CmdOrCtrl+Enter")
				quick.WaitGone()
				goModTab := win.Find(a11y.RoleTab, "go.mod")
				goModTab.WaitState(a11y.Selected)
				openQuick()
				win.Type("shortcut")
				win.Find(a11y.RoleButton, "docs/shortcuts.md").WaitState(a11y.Selected)
				win.Press("Enter")
				quick.WaitGone()
				win.Find(a11y.RoleTab, "shortcuts.md").WaitState(a11y.Selected)
				goModTab.Wait()
				openQuick()
				win.Find(a11y.RoleGroup, lang.recent).Wait()
				win.Find(a11y.RoleGroup, lang.modified).Wait()
				win.Find(a11y.RoleButton, "docs/shortcuts.md").WaitState(a11y.Selected)
				goMod := win.Find(a11y.RoleButton, "go.mod")
				if goMod.Count() != 1 {
					t.Fatalf("go.mod appears %d times", goMod.Count())
				}
				if goMod.Bounds().Y >= win.Find(a11y.RoleGroup, lang.modified).Bounds().Y {
					t.Fatal("go.mod is missing from recently opened files")
				}
				shot("quick-open-default")
				win.Type("配pg")
				win.Find(a11y.RoleButton, "internal/workbench/editor/config/配置Panel.go").WaitState(a11y.Selected)
				shot("quick-open-match")
				win.Press("CmdOrCtrl+A")
				win.Type("zzz-no-such-file")
				win.Find(a11y.RoleText, lang.empty).Wait()
				shot("quick-open-empty")
				win.Press("Escape")
				quick.WaitGone()

				win.Press("CmdOrCtrl+K")
				command := win.Find(a11y.RoleDialog, lang.command)
				command.Wait()
				for _, group := range []string{lang.actions, lang.tabs, "SSH"} {
					win.Find(a11y.RoleGroup, group).Wait()
				}
				shot("command-palette-default")
				win.Type("claude")
				win.Find(a11y.RoleOption, lang.agent).WaitState(a11y.Selected)
				shot("command-palette-agent")
				win.Press("Escape")
				command.WaitGone()
			})
		}
	}
}
