package e2e

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EOverlayDismiss(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			root, daemon, _ := workspaceFixtureWithState(t, func(string) model.State {
				state := model.NewState()
				state.SSHHosts = []model.SSHHost{{
					ID: "test-host", Name: "T52 fixture", User: "tester", Host: "example.invalid", Port: 22, Auth: "agent",
				}}
				return state
			})
			app := automation.LaunchOptions(t, repositoryRoot, automation.Options{
				Args: []string{"--data-dir", root, "--appearance", appearance, "--settings"},
				Env:  []string{"HOME=" + root, "CLAUDE_CONFIG_DIR=" + filepath.Join(root, "claude"), "CODEX_HOME=" + filepath.Join(root, "codex")},
			})
			win := ohttyWindow(app)
			button := func(name string) *automation.Locator { return win.Find(a11y.RoleButton, name) }
			dialog := func(name string) *automation.Locator { return win.Find(a11y.RoleDialog, name) }
			snapshot := func(name string) {
				if dir := os.Getenv("OHTTY_DISMISS_EVIDENCE"); dir != "" {
					// The dialog is accessible as soon as its entrance animation starts.
					time.Sleep(450 * time.Millisecond)
					win.SaveScreenshot(filepath.Join(dir, name+"-"+appearance+".png"))
				}
			}

			win.Move(8, 72)
			button("设置 主机").Click()
			b := button("设置 已知主机").Bounds()
			outside := func() { win.Click(b.X+b.W/2, b.Y+b.H/2) }
			host := dialog("添加主机")
			button("添加").Click()
			host.Wait()
			snapshot("host-clean")
			outside()
			host.WaitGone()
			button("设置 主机").WaitState(a11y.Selected)

			button("添加").Click()
			host.Wait()
			name := win.Find(a11y.RoleTextbox, "名称")
			name.SetValue("T52 草稿")
			name.WaitValue("T52 草稿")
			outside()
			discard := dialog("放弃未保存的修改？")
			discard.Wait()
			snapshot("host-discard")
			win.Press("Escape")
			discard.WaitGone()
			host.Wait()
			if got := name.Node().Value; got != "T52 草稿" {
				t.Fatalf("continue editing lost the host name: %q", got)
			}
			win.Press("Escape")
			discard.Wait()
			button("放弃").Click()
			discard.WaitGone()
			host.WaitGone()
			button("设置 主机").WaitState(a11y.Selected)

			button("添加").Click()
			host.Wait()
			win.Press("Escape")
			host.WaitGone()

			button("编辑 T52 fixture").Click()
			edit := dialog("编辑主机 · T52 fixture")
			edit.Wait()
			colors := win.Find(a11y.RoleCombobox, "单独终端配色")
			colors.Click()
			colors.WaitState(a11y.Expanded)
			outside()
			edit.Wait()
			if colors.Node().States&a11y.Expanded != 0 {
				t.Fatal("the first outside click did not dismiss the nested select")
			}
			colors.Click()
			colors.WaitState(a11y.Expanded)
			win.Press("Escape")
			edit.Wait()
			if colors.Node().States&a11y.Expanded != 0 {
				t.Fatal("Escape did not dismiss the nested select")
			}
			button("删除主机").Click()
			remove := dialog("删除主机？")
			remove.Wait()
			snapshot("host-delete")
			outside()
			remove.WaitGone()
			edit.Wait()
			button("删除主机").Click()
			remove.Wait()
			win.Press("Escape")
			remove.WaitGone()
			edit.Wait()
			win.Press("Escape")
			edit.WaitGone()
			if daemon.State().SSHHost("test-host") == nil {
				t.Fatal("cancelling the delete dialog deleted the host")
			}

			button("返回应用").Click()
			settings := button("侧栏更多操作")
			settings.Wait()
			belowMenu := button("命令面板").Bounds()
			clickSearch := func() { win.Click(belowMenu.X+belowMenu.W/2, belowMenu.Y+belowMenu.H/2) }
			newGroup := win.Find(a11y.RoleMenuItem, "新建分组…")
			settings.ClickPointer()
			newGroup.Wait()
			snapshot("sidebar-menu")
			clickSearch()
			newGroup.WaitGone()
			if dialog("命令面板").Count() != 0 {
				t.Fatal("dismissing the menu activated the search button")
			}
			settings.ClickPointer()
			newGroup.Wait()
			win.Press("Escape")
			newGroup.WaitGone()

			settings.ClickPointer()
			newGroup.Wait()
			newGroup.Click()
			group := dialog("新建分组")
			group.Wait()
			win.Click(8, 72)
			group.WaitGone()
			settings.ClickPointer()
			newGroup.Wait()
			newGroup.Click()
			groupName := win.Find(a11y.RoleTextbox, "新分组名称")
			groupName.Click()
			win.Type("T52 分组草稿")
			win.Click(8, 72)
			discard.Wait()
			button("放弃").Click()
			group.WaitGone()

			clickSearch()
			dialog("命令面板").Wait()
			win.Click(8, 72)
			dialog("命令面板").WaitGone()
			win.Press("CmdOrCtrl+K")
			dialog("命令面板").Wait()
			win.Press("Escape")
			dialog("命令面板").WaitGone()

			button("＋ 新建会话").Click()
			dialog("新建会话").Wait()
			win.Click(8, 72)
			dialog("新建会话").WaitGone()
			button("＋ 新建会话").Click()
			dialog("新建会话").Wait()
			win.Press("Escape")
			dialog("新建会话").WaitGone()

		})
	}
}

func TestE2EComposerOverlayDismiss(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			testAIChatRoundTrip(t, "codex", aiChatTestOptions{composerTheme: appearance})
		})
	}
}
