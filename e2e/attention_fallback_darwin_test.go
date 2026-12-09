package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

type deniedNotificationFixture struct{}

func (deniedNotificationFixture) Send(string, string, model.AttentionEvent, bool) (string, error) {
	return "", nil
}
func (deniedNotificationFixture) Remove(string) error { return nil }

func TestE2EAttentionFallbackWhenNotificationsDenied(t *testing.T) {
	root, d, remote := workspaceFixtureWithDaemon(t, nil, func(db *store.Store, _ ipc.Profile) (*daemon.Daemon, error) {
		d, err := daemon.Open(db, nil)
		if err == nil {
			d.SetPermissionHandlers(daemon.PermissionHandlers{
				Status: func(context.Context) permissions.Snapshot {
					return permissions.Snapshot{Notification: permissions.Denied}
				},
			})
		}
		return d, err
	})
	go d.RunNotifications(deniedNotificationFixture{})
	home := t.TempDir()
	cache, err := exec.Command("go", "env", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	modCache, buildCache, _ := strings.Cut(strings.TrimSpace(string(cache)), "\n")
	t.Setenv("GOMODCACHE", modCache)
	t.Setenv("GOCACHE", buildCache)
	t.Setenv("HOME", home)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	binary := filepath.Join(root, "ohtty-hook")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build hook: %v\n%s", err, out)
	}
	call := func(req ipc.Control) ipc.Result {
		t.Helper()
		var result ipc.Result
		if err := remote.Call(ctx, req, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	workspace := call(ipc.Control{Op: "create", Name: "AI Workspace", Dir: root, Command: model.Command{Kind: model.Shell}})
	background := call(ipc.Control{Op: "createTab", SessionID: workspace.SessionID, Command: model.Command{Kind: model.Shell}})
	call(ipc.Control{Op: "selectTab", SessionID: workspace.SessionID, TabID: workspace.TabID})
	stream, err := remote.Attach(ctx, background.PaneID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	front := notificationForegroundApp(t)
	t.Cleanup(func() { _ = exec.Command("/usr/bin/open", front).Run() })
	app := automation.LaunchOptions(t, repositoryRoot, automation.Options{
		Args: []string{"--data-dir", root, "--session", workspace.SessionID, "--tab", workspace.TabID, "--notification", "--appearance", "light"},
		Env:  []string{"HOME=" + home, "SHELL=/bin/sh", "TANGO_LAUNCH_BACKGROUND=0"},
	})
	win := ohttyWindow(app)
	win.Find(a11y.RoleButton, "打开通知设置").Wait()
	waitForNotificationWindowFocus(t, app, true)

	payload := `{"type":"agent-turn-complete","turn-id":"fixture-turn","last-assistant-message":"已完成测试报告"}`
	if _, err := stream.Write([]byte("'" + binary + "' notify codex '" + payload + "'\n")); err != nil {
		t.Fatal(err)
	}
	win.FindContains(a11y.RoleText, "AI Workspace · 跑完").Wait()
	if dir := os.Getenv("OHTTY_ATTENTION_EVIDENCE"); dir != "" {
		time.Sleep(350 * time.Millisecond) // Capture the toast after its entrance animation.
		win.SaveScreenshot(filepath.Join(dir, "notification-denied.png"))
	}
	win.Find(a11y.RoleButton, "关闭通知权限提示").Click()
	win.Find(a11y.RoleButton, "打开通知设置").WaitGone()
	win.Find(a11y.RoleButton, "设置菜单").Click()
	win.Find(a11y.RoleMenuItem, "设置…").Click()
	win.Find(a11y.RoleButton, "设置 权限").Click()
	win.Find(a11y.RoleText, "已拒绝").Wait()
}
