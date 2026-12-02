package e2e

import (
	"testing"
	"time"

	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ESettingsQuickMenu(t *testing.T) {
	isolateT54Home(t)
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			root, daemon, _ := workspaceFixture(t)
			app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance)
			win := ohttyWindow(app)
			menu := win.Find(a11y.RoleButton, "设置菜单")
			item := func(name string) *automation.Locator { return win.Find(a11y.RoleMenuItem, name) }
			submenu := func(name string) {
				t.Helper()
				item(name).Click()
				item(name).WaitState(a11y.Expanded)
			}
			menu.Click()
			item("帮助").Wait()
			item("键盘快捷键").WaitGone()
			if got := item("设置…").Node().Shortcut; got != "⌘," {
				t.Fatalf("settings shortcut = %q", got)
			}
			t54Screenshot(win, appearance, "gear-menu")
			submenu("帮助")
			for _, name := range []string{"键盘快捷键", "钩子健康检查", "检查更新", "文档", "GitHub", "反馈"} {
				item(name).Wait()
			}
			t54Screenshot(win, appearance, "gear-help")
			win.Press("Escape")
			item("帮助").WaitGone()

			menu.Click()
			submenu("外观")
			before, after := "浅色", "深色"
			if appearance == "dark" {
				before, after = after, before
			}
			win.Find(a11y.RoleMenuItemRadio, before).WaitState(a11y.Checked)
			t54Screenshot(win, appearance, "gear-appearance")
			win.Find(a11y.RoleMenuItemRadio, after).Click()
			menu.Click()
			submenu("外观")
			win.Find(a11y.RoleMenuItemRadio, after).WaitState(a11y.Checked)
			win.Press("Escape")
			item("帮助").WaitGone()

			menu.Click()
			submenu("提醒")
			item("当前状态 · 未开启勿扰").Wait()
			item("勿扰 1 小时").Click()
			waitMuted := func(want bool) {
				t.Helper()
				for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(25 * time.Millisecond) {
					if time.Now().Before(daemon.State().Settings.Notifications.MutedUntil) == want {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("saved Do Not Disturb state did not become %t", want)
					}
				}
			}
			waitMuted(true)
			menu.Click()
			submenu("提醒")
			win.FindContains(a11y.RoleMenuItem, "当前状态 · 勿扰至").Wait()
			changedAppearance := "dark"
			if appearance == "dark" {
				changedAppearance = "light"
			}
			t54Screenshot(win, changedAppearance, "gear-notifications")
			now := time.Now()
			tomorrow := now.AddDate(0, 0, 1)
			midnight := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 0, 0, 0, 0, now.Location())
			item("到明天").Click()
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(25 * time.Millisecond) {
				got := daemon.State().Settings.Notifications.MutedUntil
				if got.Equal(midnight) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("Do Not Disturb ends at %v, want %v", got, midnight)
				}
			}
			menu.Click()
			submenu("提醒")
			item("关闭勿扰").Click()
			waitMuted(false)

			menu.Click()
			item("主机…").Click()
			win.Find(a11y.RoleButton, "设置 主机").WaitState(a11y.Selected)
			win.Find(a11y.RoleButton, "返回应用").Click()
			menu.Click()
			item("AI 工具…").Click()
			win.Find(a11y.RoleButton, "设置 AI 工具").WaitState(a11y.Selected)
			win.Find(a11y.RoleButton, "返回应用").Click()
			menu.Click()
			item("退出后台服务").Click()
			confirm := win.Find(a11y.RoleDialog, "退出后台服务？")
			confirm.Wait()
			win.FindContains(a11y.RoleText, "结束所有会话").Wait()
			win.Find(a11y.RoleButton, "取消").Click()
			confirm.WaitGone()
		})
	}
}
