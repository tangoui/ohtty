package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ESidebarPresentation(t *testing.T) {
	root, daemon, remote := workspaceFixture(t)
	call := func(control ipc.Control) ipc.Result {
		t.Helper()
		var result ipc.Result
		if err := remote.Call(t.Context(), control, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	call(ipc.Control{Op: "createGroup", Name: "开发"})
	group := daemon.State().Groups[0].ID
	create := func(name, dir, group string, command model.Command) ipc.Result {
		return call(ipc.Control{Op: "create", Name: name, GroupID: group, Dir: dir, Command: command})
	}
	repo := filepath.Join(root, "ohssh")
	api := filepath.Join(repo, "api")
	if err := os.MkdirAll(api, 0700); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", repo, "init", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	script := func(name, contents string) string {
		t.Helper()
		file := filepath.Join(root, name)
		if err := os.WriteFile(file, []byte("#!/bin/sh\n"+contents+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		return file
	}
	shell := model.Command{Kind: model.Shell}
	active := create("ohssh · zsh", repo, "", shell)
	state := daemon.State()
	project := state.Session(active.SessionID).GroupID
	for _, name := range []string{"构建终端", "测试终端"} {
		result := call(ipc.Control{Op: "createTab", SessionID: active.SessionID, Command: shell})
		call(ipc.Control{Op: "renameTab", SessionID: active.SessionID, TabID: result.TabID, Name: name})
	}
	claude := script("claude", `printf 'T24-INSTANCE:%s\n' "$OHSSH_PANE_INSTANCE"; exec sleep 60`)
	pending := create("侧栏验收 · Claude", repo, project, model.Command{Kind: model.Custom, Text: claude})
	pnpm := script("pnpm", "exec sleep 60")
	create("", api, project, model.Command{Kind: model.Custom, Text: pnpm + " dev"})
	create("发布检查", root, group, shell)
	stream, err := remote.Attach(t.Context(), pending.PaneID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	menu := func(win *automation.Window, mode string) {
		t.Helper()
		win.Find(a11y.RoleButton, "侧栏更多操作").Click()
		parent := win.Find(a11y.RoleMenuItem, "显示方式").Bounds()
		win.Move(parent.X+parent.W/2, parent.Y+parent.H/2)
		win.Find(a11y.RoleMenuItem, mode).Click()
	}
	saveEvidence := func(win *automation.Window, state string) {
		t.Helper()
		if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "sidebar-"+state+".png"))
		}
	}
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, ".", "--data-dir", root, "--appearance", appearance, "--session", active.SessionID)
		win := ohsshWindow(app)
		if appearance == "light" {
			// Read the isolated shell's own hook instance through its terminal view.
			win.Find(a11y.RoleButton, "侧栏验收 · Claude").Click()
			terminal := win.Find(a11y.RoleTextbox, "Terminal")
			pattern := regexp.MustCompile("T24-INSTANCE:([A-Z2-7]{26})")
			var match []string
			for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
				if match = pattern.FindStringSubmatch(terminal.Value()); match != nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if match == nil {
				t.Fatal("fixture shell did not expose its notification instance")
			}
			win.Find(a11y.RoleButton, "ohssh · zsh").Click()
			call(ipc.Control{Op: "notifyEvent", SessionID: pending.SessionID, PaneID: pending.PaneID, Hook: ipc.HookReport{
				Agent: model.Claude, Instance: match[1], Reason: model.Answer, Summary: "是否先验证紧凑布局？",
			}})
			win.Find(a11y.RoleButton, "需要处理 · 1").Wait()
			if open := win.Find(a11y.RoleButton, "展开 ohssh · zsh"); open.Count() > 0 {
				open.Click()
			}
		}

		row := win.Find(a11y.RoleButton, "ohssh · zsh")
		row.WaitState(a11y.Selected)
		if appearance == "dark" {
			if got := row.Bounds().H; got != 44 {
				t.Fatalf("reopened card row height = %v, want 44", got)
			}
			menu(win, "紧凑列表")
		}
		if got := row.Bounds().H; got != 30 {
			t.Fatalf("list row height = %v, want 30", got)
		}
		pendingRow := win.Find(a11y.RoleButton, "侧栏验收 · Claude").Node()
		if pendingRow.Bounds.H != 44 || !strings.Contains(pendingRow.Description, "是否先验证紧凑布局？") {
			t.Fatalf("list-mode reminder card = %+v", pendingRow)
		}
		saveEvidence(win, "list-"+appearance)
		menu(win, "卡片")
		row.WaitState(a11y.Selected)
		if got := row.Bounds().H; got != 44 {
			t.Fatalf("card row height = %v, want 44", got)
		}
		win.Find(a11y.RoleButton, "api · pnpm dev").Wait()
		if desc := row.Node().Description; !strings.Contains(desc, "main") || !strings.Contains(desc, "刚刚") {
			t.Fatalf("card metadata = %q", desc)
		}
		saveEvidence(win, "cards-"+appearance)
		if appearance == "dark" {
			win.Find(a11y.RoleButton, "设置菜单").Click()
			win.Find(a11y.RoleMenuItem, "设置").Click()
			win.Find(a11y.RoleButton, "设置 外观").Click()
			mode := win.Find(a11y.RoleCombobox, "侧栏显示方式")
			mode.Click()
			win.Find(a11y.RoleOption, "紧凑列表").Click()
			density := win.Find(a11y.RoleCombobox, "侧栏会话密度")
			density.Click()
			win.Find(a11y.RoleOption, "紧凑").Click()
			win.Find(a11y.RoleSwitch, "待处理会话使用卡片").Click()
			win.Find(a11y.RoleButton, "返回应用").Click()
			if row.Bounds().H != 24 || win.Find(a11y.RoleButton, "侧栏验收 · Claude").Bounds().H != 24 {
				t.Fatal("appearance settings did not apply compact list with plain reminders")
			}
			saveEvidence(win, "list-compact-dark")
			menu(win, "卡片")
			if row.Bounds().H != 34 {
				t.Fatal("switch to cards did not keep compact density")
			}
			saveEvidence(win, "cards-compact-dark")
			win.Find(a11y.RoleButton, "折叠侧栏").Click()
			row.WaitState(a11y.Selected)
			if row.Bounds().H != 24 {
				t.Fatal("collapsed sidebar did not show the selected avatar")
			}
			saveEvidence(win, "avatars-dark")
		}
		app.Quit()
	}
}
