package e2e

import (
	"context"
	"math"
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

func TestE2EThreePaneAppearance(t *testing.T) {
	profile, _, remote := workspaceFixture(t)
	directory := filepath.Join(profile, "workspace")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	var created, right, bottom ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Name: "分屏示例", Dir: directory,
		Command: model.Command{Kind: model.Shell}}, &created); err != nil {
		t.Fatal(err)
	}
	for _, spec := range []struct {
		parent    *ipc.Result
		result    *ipc.Result
		direction model.Direction
	}{{&created, &right, model.Across}, {&right, &bottom, model.Down}} {
		if err := remote.Call(t.Context(), ipc.Control{Op: "split", SessionID: created.SessionID,
			PaneID: spec.parent.PaneID, Direction: spec.direction}, spec.result); err != nil {
			t.Fatal(err)
		}
	}
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", appearance, "--pane", right.PaneID)
		win := ohttyWindow(app)
		waitTerminalPanes(t, win, 3)
		win.Find(a11y.RoleButton, "聚焦分屏 zsh · workspace 2").Click()
		win.Find(a11y.RoleTextbox, "Terminal").WaitState(a11y.Focused)
		win.Type("printf 'Active %s · %s\\n' 'terminal' '" + appearance + "'")
		win.Press("Enter")
		active := win.Locate(automation.Query{Role: "textbox", Name: "Terminal", States: []string{"focused"}})
		for deadline := time.Now().Add(4 * time.Second); !strings.Contains(active.Value(), "Active terminal · "+appearance); {
			if time.Now().After(deadline) {
				t.Fatalf("focused pane did not print its marker\n%s", win.Dump())
			}
			time.Sleep(25 * time.Millisecond)
		}
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "three-panes-"+appearance+".png"))
		}
		app.Quit()
	}
}

func TestE2EPolishThemes(t *testing.T) {
	root, daemon, remote := workspaceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 28*time.Second)
	defer cancel()
	dir := filepath.Join(root, "workspace")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture Git %v: %v\n%s", args, err, out)
		}
	}
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-b", "main")
	write("# Workspace\n\nReview changes before publishing.\n")
	git("add", "notes.md")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false", "commit", "-m", "Add workspace notes")
	write("# Workspace\n\nReview staged changes before publishing.\n")
	binary := filepath.Join(root, "ohtty-hook")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build fixture hook: %v\n%s", err, out)
	}
	var working, failed, single ipc.Result
	for _, fixture := range []struct {
		name, command string
		result        *ipc.Result
	}{
		{"ohtty 界面打磨", "printf 'ohtty workspace\\n'; exec env PS1='fixture % ' /bin/zsh -f", &working},
		{"数据库迁移测试", "exit 7", &failed},
		{"单分屏示例", "printf 'Single terminal ready\\n'; exec env PS1='fixture % ' /bin/zsh -f", &single},
	} {
		err := remote.Call(ctx, ipc.Control{Op: "create", Name: fixture.name, Dir: dir, Command: model.Command{Kind: model.Custom, Text: fixture.command}}, fixture.result)
		if err != nil {
			t.Fatal(err)
		}
	}
	var right ipc.Result
	if err := remote.Call(ctx, ipc.Control{Op: "split", SessionID: working.SessionID, PaneID: working.PaneID, Direction: model.Across}, &right); err != nil {
		t.Fatal(err)
	}
	stream, err := remote.Attach(ctx, right.PaneID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	hook := quote("{\"hook_event_name\":\"Notification\",\"notification_type\":\"permission_prompt\",\"message\":\"确认执行检查\"}")
	if _, err := stream.Write([]byte("PS1='fixture % '; printf '%s' " + hook + " | " + quote(binary) + " notify claude; clear; printf 'Review queue ready\\n'\n")); err != nil {
		t.Fatal(err)
	}
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", working.SessionID, "--appearance", appearance)
		win := ohttyWindow(app)
		waitTerminalPanes(t, win, 2)
		failed := win.Find(a11y.RoleButton, "数据库迁移测试")
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(failed.Node().Description, "失败 · 退出 7") {
			if time.Now().After(deadline) {
				t.Fatal("missing failed session status")
			}
			time.Sleep(30 * time.Millisecond)
		}
		waitTerminalText(t, win, "ohtty workspace")
		win.Find(a11y.RoleButton, "数据库迁移测试").Click()
		win.Find(a11y.RoleButton, "数据库迁移测试").WaitState(a11y.Selected)
		win.Find(a11y.RoleButton, "ohtty 界面打磨").Click()
		win.Find(a11y.RoleButton, "ohtty 界面打磨").WaitState(a11y.Selected)
		win.Find(a11y.RoleText, "等审批").Last().Wait()
		waitTerminalText(t, win, "ohtty workspace")
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "t17-split-"+appearance+".png"))
		}
		win.Press("CmdOrCtrl+Shift+G")
		win.Find(a11y.RoleButton, "worktree M notes.md").Click()
		win.Find(a11y.RoleGroup, "Git 差异").WaitState(a11y.ReadOnly)
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "t17-git-"+appearance+".png"))
		}
		win.Press("CmdOrCtrl+1")
		win.Find(a11y.RoleButton, "单分屏示例").Click()
		waitTerminalPanes(t, win, 1)
		waitTerminalText(t, win, "Single terminal ready")
		if win.FindContains(a11y.RoleButton, "聚焦分屏").Count() != 0 {
			t.Fatal("single terminal still has a pane header")
		}
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "t17-single-"+appearance+".png"))
		}
		win.Find(a11y.RoleButton, "设置菜单").Click()
		win.Find(a11y.RoleMenuItem, "设置…").Wait()
		win.Find(a11y.RoleMenuItem, "退出后台服务").Wait()
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "t17-menu-"+appearance+".png"))
		}
		win.Find(a11y.RoleMenuItem, "设置…").Click()
		win.Find(a11y.RoleText, "设置 / 通用").Wait()
		win.Find(a11y.RoleSwitch, "登录时启动").Wait()
		if win.Find(a11y.RoleButton, "保存").Count() != 0 {
			t.Fatal("settings exposed a manual save button")
		}
		if win.Find(a11y.RoleButton, "单分屏示例").Count() != 0 {
			t.Fatal("terminal tabs remained visible on the full-window settings page")
		}
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "t17-settings-"+appearance+".png"))
		}
		startAtLogin := daemon.State().Settings.StartAtLogin
		win.Find(a11y.RoleSwitch, "登录时启动").Click()
		for deadline := time.Now().Add(5 * time.Second); daemon.State().Settings.StartAtLogin == startAtLogin; {
			if time.Now().After(deadline) {
				t.Fatal("login setting did not save automatically")
			}
			time.Sleep(20 * time.Millisecond)
		}
		win.Find(a11y.RoleButton, "设置 快捷键").Click()
		win.Find(a11y.RoleText, "设置 / 快捷键").Wait()
		win.Find(a11y.RoleText, "新建窗口").Wait()
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "t17-shortcuts-"+appearance+".png"))
		}
		win.Find(a11y.RoleButton, "返回应用").Click()
		win.Find(a11y.RoleButton, "单分屏示例").WaitState(a11y.Selected)
		win.Press("CmdOrCtrl+B")
		toggle := win.Find(a11y.RoleButton, "展开侧栏").Bounds()
		tab := win.FindContains(a11y.RoleTab, "printf · workspace").Bounds()
		if toggle.X < 88 || tab.X < toggle.X+toggle.W {
			t.Fatalf("compact title controls overlap macOS traffic lights: toggle=%v tab=%v", toggle, tab)
		}
		gear := win.Find(a11y.RoleButton, "设置菜单").Bounds()
		service := win.FindContains(a11y.RoleText, "后台服务 运行中").Bounds()
		session := win.Find(a11y.RoleButton, "单分屏示例").Bounds()
		for name, center := range map[string]float64{
			"tab": float64(tab.Y + tab.H/2), "sidebar toggle": float64(toggle.Y + toggle.H/2),
		} {
			if math.Abs(center-16) > .5 {
				t.Errorf("%s vertical center %.1f pt, want 16 pt ±0.5", name, center)
			}
		}
		for name, center := range map[string]float64{
			"session": float64(session.X + session.W/2), "daemon indicator": float64(service.X + service.W/2),
			"settings menu": float64(gear.X + gear.W/2),
		} {
			if math.Abs(center-22) > .5 {
				t.Errorf("%s horizontal center %.1f pt, want 22 pt ±0.5", name, center)
			}
		}
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "compact-title-"+appearance+".png"))
		}
		win.Move(float32(session.X+session.W/2), float32(session.Y+session.H/2))
		tip := win.FindContains(a11y.RoleTooltip, "单分屏示例").Bounds()
		if tip.X < session.X+session.W || math.Abs(float64(tip.Y+tip.H/2-session.Y-session.H/2)) > 2 {
			t.Fatalf("session tooltip is not centered to the right: avatar=%v tooltip=%v", session, tip)
		}
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "compact-avatar-"+appearance+".png"))
		}
		win.Press("CmdOrCtrl+B")
		app.Quit()
	}
}
