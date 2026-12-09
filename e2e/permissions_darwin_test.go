package e2e

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	permissionui "github.com/tangoui/ohtty/internal/ui/platform/permissions"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EMacOSPermissions(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			var snapshot atomic.Pointer[permissions.Snapshot]
			var requests atomic.Int32
			partial := permissions.Snapshot{
				Notification: permissions.Undetermined,
				FullDisk:     permissions.Denied,
				LoginItem:    permissions.Denied,
				HelperPath:   "/Applications/ohtty.app/Contents/Helpers/ohtty.app",
				Automation: []permissions.AutomationTarget{
					{Name: "Terminal", BundleID: "com.apple.Terminal", Status: permissions.Denied},
					{Name: "iTerm2", BundleID: "com.googlecode.iterm2", Status: permissions.Unknown},
				},
			}
			allowed := partial
			allowed.Notification, allowed.FullDisk, allowed.LoginItem = permissions.Allowed, permissions.Allowed, permissions.Allowed
			allowed.Automation = []permissions.AutomationTarget{
				{Name: "Terminal", BundleID: "com.apple.Terminal", Status: permissions.Allowed},
				{Name: "iTerm2", BundleID: "com.googlecode.iterm2", Status: permissions.Allowed},
			}
			snapshot.Store(&partial)
			profile, _, _ := workspaceFixtureWithDaemon(t, nil, func(db *store.Store, _ ipc.Profile) (*daemon.Daemon, error) {
				d, err := daemon.Open(db, nil)
				if err != nil {
					return nil, err
				}
				d.SetPermissionHandlers(daemon.PermissionHandlers{
					Status: func(context.Context) permissions.Snapshot { return *snapshot.Load() },
					RequestNotifications: func() error {
						requests.Add(1)
						snapshot.Store(&allowed)
						return nil
					},
				})
				return d, nil
			})
			app := automation.LaunchOptions(t, repositoryRoot, automation.Options{
				Args: []string{"--data-dir", profile, "--appearance", appearance},
				Env:  []string{"HOME=" + t.TempDir(), "SHELL=/bin/sh"},
			})
			win := ohttyWindow(app)
			hint := win.Find(a11y.RoleButton, "检查 macOS 权限")
			hint.Click()
			win.Find(a11y.RoleText, "未允许").Wait()
			win.Find(a11y.RoleButton, "重新检查").Wait()
			capture := func(state string) {
				if dir := os.Getenv("OHTTY_PERMISSIONS_EVIDENCE"); dir != "" {
					win.SaveScreenshot(filepath.Join(dir, "permissions-"+state+"-"+appearance+".png"))
				}
			}
			capture("partial")
			win.Find(a11y.RoleButton, "完全磁盘访问 · 详细步骤").Click()
			win.Find(a11y.RoleButton, "重启后台服务").Wait()
			win.Find(a11y.RoleButton, "完全磁盘访问 · 详细步骤").Click()
			if requests.Load() != 0 {
				t.Fatal("opening or checking the page requested notification permission")
			}
			win.Find(a11y.RoleButton, "请求通知权限").Click()
			win.Find(a11y.RoleText, "已注册").Wait()
			if requests.Load() != 1 {
				t.Fatalf("notification requests = %d", requests.Load())
			}
			capture("all-allowed")
			rows := []struct{ name, detail string }{
				{"通知", "系统设置 › 通知"},
				{"完全磁盘访问", "输入以下路径"},
				{"自动化 · Terminal", "调整 Terminal 的开关"},
				{"自动化 · iTerm2", "调整 iTerm2 的开关"},
				{"钥匙串", "选择「始终允许」"},
				{"登录项和后台运行", "管理登录项"},
			}
			if permissionui.HasLocalNetworkPanel() {
				rows = append(rows, struct{ name, detail string }{"本地网络", "调整 ohtty 的权限"})
			}
			for _, row := range rows {
				toggle := win.Find(a11y.RoleButton, row.name+" · 详细步骤")
				detail := win.FindContains(a11y.RoleText, row.detail)
				toggle.Click()
				detail.Wait()
				if row.name == "登录项和后台运行" {
					capture("single-expanded")
				}
				toggle.Click()
				detail.WaitGone()
			}
			for _, row := range rows {
				win.Find(a11y.RoleButton, row.name+" · 详细步骤").Click()
				win.FindContains(a11y.RoleText, row.detail).Wait()
			}
			win.Scroll(700, 400, 0, 400)
			capture("all-expanded")
			for _, row := range slices.Backward(rows) {
				win.Find(a11y.RoleButton, row.name+" · 详细步骤").Click()
				win.FindContains(a11y.RoleText, row.detail).WaitGone()
			}
			capture("collapsed")
			win.Find(a11y.RoleButton, "前往通用").Click()
			win.Find(a11y.RoleSwitch, "登录时启动").Wait()
			win.Find(a11y.RoleButton, "设置 权限").Click()
			snapshot.Store(&partial)
			win.Find(a11y.RoleButton, "重新检查").Click()
			win.Find(a11y.RoleButton, "请求通知权限").Wait()
			win.Find(a11y.RoleButton, "返回应用").Click()
			hint.Wait()
			win.Find(a11y.RoleButton, "关闭权限提示").Click()
			hint.WaitGone()
		})
	}
}
