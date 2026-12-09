package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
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
	repo := filepath.Join(root, "ohtty")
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
	active := create("ohtty · zsh", repo, "", shell)
	state := daemon.State()
	project := state.Session(active.SessionID).GroupID
	for _, name := range []string{"构建终端", "测试终端"} {
		result := call(ipc.Control{Op: "createTab", SessionID: active.SessionID, Command: shell})
		call(ipc.Control{Op: "renameTab", SessionID: active.SessionID, TabID: result.TabID, Name: name})
	}
	claude := script("claude", `printf 'T24-INSTANCE:%s\n' "$OHTTY_PANE_INSTANCE"; exec sleep 60`)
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
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "sidebar-"+state+".png"))
		}
	}
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance, "--session", active.SessionID)
		win := ohttyWindow(app)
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
			win.Find(a11y.RoleButton, "ohtty · zsh").Click()
			call(ipc.Control{Op: "notifyEvent", SessionID: pending.SessionID, PaneID: pending.PaneID, Hook: ipc.HookReport{
				Agent: model.Claude, Instance: match[1], Reason: model.Answer, Summary: "是否先验证紧凑布局？",
			}})
			win.Find(a11y.RoleButton, "需要处理 · 1").Wait()
			if open := win.Find(a11y.RoleButton, "展开 ohtty · zsh"); open.Count() > 0 {
				open.Click()
			}
		}

		row := win.Find(a11y.RoleButton, "ohtty · zsh")
		row.WaitState(a11y.Selected)
		if appearance == "dark" {
			if got := row.Bounds().H; got != 32 {
				t.Fatalf("reopened card row height = %v, want 32", got)
			}
			menu(win, "紧凑列表")
		}
		if got := row.Bounds().H; got != 32 {
			t.Fatalf("list row height = %v, want 32", got)
		}
		pendingRow := win.Find(a11y.RoleButton, "侧栏验收 · Claude").Node()
		if pendingRow.Bounds.H != 32 || !strings.Contains(pendingRow.Description, "是否先验证紧凑布局？") {
			t.Fatalf("list-mode reminder card = %+v", pendingRow)
		}
		saveEvidence(win, "list-"+appearance)
		menu(win, "卡片")
		row.WaitState(a11y.Selected)
		if got := row.Bounds().H; got != 32 {
			t.Fatalf("card row height = %v, want 32", got)
		}
		win.Find(a11y.RoleButton, "api · pnpm dev").Wait()
		if desc := row.Node().Description; !strings.Contains(desc, "main") || !strings.Contains(desc, "刚刚") {
			t.Fatalf("card metadata = %q", desc)
		}
		saveEvidence(win, "cards-"+appearance)
		if appearance == "dark" {
			win.Find(a11y.RoleButton, "设置菜单").Click()
			win.Find(a11y.RoleMenuItem, "设置…").Click()
			win.Find(a11y.RoleButton, "设置 外观").Click()
			mode := win.Find(a11y.RoleCombobox, "侧栏显示方式")
			mode.Click()
			win.Find(a11y.RoleOption, "紧凑列表").Click()
			density := win.Find(a11y.RoleCombobox, "侧栏会话密度")
			density.Click()
			win.Find(a11y.RoleOption, "紧凑").Click()
			win.Find(a11y.RoleSwitch, "待处理会话使用卡片").Click()
			win.Find(a11y.RoleButton, "返回应用").Click()
			if row.Bounds().H != 32 || win.Find(a11y.RoleButton, "侧栏验收 · Claude").Bounds().H != 32 {
				t.Fatal("appearance settings did not apply compact list with plain reminders")
			}
			saveEvidence(win, "list-compact-dark")
			menu(win, "卡片")
			if row.Bounds().H != 32 {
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

func TestE2ESidebarSessionTree(t *testing.T) {
	root, _, remote := workspaceFixture(t)
	call := func(control ipc.Control) ipc.Result {
		t.Helper()
		var result ipc.Result
		if err := remote.Call(t.Context(), control, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	const sessionName = "项目会话"
	dir := filepath.Join(root, "project")
	child := filepath.Join(dir, "api")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	command := model.Command{Kind: model.Shell}
	session := call(ipc.Control{Op: "create", Name: sessionName, Dir: dir, Command: command})
	call(ipc.Control{Op: "renameTab", SessionID: session.SessionID, TabID: session.TabID, Name: "主终端"})
	create := func(command model.Command) ipc.Result {
		return call(ipc.Control{Op: "createTab", SessionID: session.SessionID, Command: command})
	}
	shell := create(command)
	call(ipc.Control{Op: "renameTab", SessionID: session.SessionID, TabID: shell.TabID, Name: "备用终端"})
	cases := []struct {
		agent  model.CommandKind
		reason model.Reason
		label  string
		pane   string
	}{{model.Codex, model.Done, "跑完", ""}, {model.Claude, model.Approval, "等审批", ""}}
	for i := range cases {
		kind := string(cases[i].agent)
		file := filepath.Join(root, kind)
		if err := os.WriteFile(file, []byte("#!/bin/sh\nprintf '%s\\n' \"$OHTTY_PANE_INSTANCE\" > \"$0.instance\"\nexec sleep 60\n"), 0700); err != nil {
			t.Fatal(err)
		}
		created := create(model.Command{Kind: model.Custom, Text: file})
		cases[i].pane = created.PaneID
	}
	call(ipc.Control{Op: "selectTab", SessionID: session.SessionID, TabID: session.TabID})
	ordinary := call(ipc.Control{Op: "create", Name: "本地开发", Dir: dir, Command: command})
	ordinaryTitle := ordinary.State.Session(ordinary.SessionID).Pane(ordinary.PaneID).LastCommand
	call(ipc.Control{Op: "createTab", SessionID: ordinary.SessionID, Command: command})
	save := func(win *automation.Window, name string) {
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, name+".png"))
		}
	}
	chooseMode := func(win *automation.Window, mode string) {
		win.Find(a11y.RoleButton, "侧栏更多操作").Click()
		submenu := win.Find(a11y.RoleMenuItem, "显示方式").Bounds()
		win.Move(submenu.X+submenu.W/2, submenu.Y+submenu.H/2)
		win.Find(a11y.RoleMenuItem, mode).Click()
	}
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance, "--session", session.SessionID)
		win := ohttyWindow(app)
		chooseMode(win, "紧凑列表")
		if expand := win.Find(a11y.RoleButton, "展开 "+sessionName); expand.Count() > 0 {
			expand.Click()
		}
		if expand := win.Find(a11y.RoleButton, "展开 本地开发"); expand.Count() > 0 {
			expand.Click()
		}
		win.Find(a11y.RoleButton, "标签页 "+ordinaryTitle).Wait()
		win.Find(a11y.RoleButton, "标签页 "+ordinaryTitle+" 2").Wait()
		search := win.Find(a11y.RoleButton, "命令面板")
		if bounds, add := search.Bounds(), win.Find(a11y.RoleButton, "＋ 新建会话").Bounds(); bounds.X < 68 || bounds.X+bounds.W > add.X || bounds.Y != add.Y {
			t.Fatalf("search should sit between traffic lights and new session: %v / %v", bounds, add)
		}
		search.Click()
		win.Find(a11y.RoleDialog, "命令面板").Wait()
		win.Press("Escape")
		primary := win.Find(a11y.RoleButton, "标签页 主终端")
		secondary := win.Find(a11y.RoleButton, "标签页 备用终端")
		if appearance == "light" {
			for _, test := range cases {
				pattern := regexp.MustCompile(`^[A-Z2-7]{26}$`)
				var instance string
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
					data, _ := os.ReadFile(filepath.Join(root, string(test.agent)+".instance"))
					if token := strings.TrimSpace(string(data)); pattern.MatchString(token) {
						instance = token
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if instance == "" {
					t.Fatalf("%s did not expose the temporary pane instance", test.agent)
				}
				primary.Click()
				call(ipc.Control{Op: "notifyEvent", SessionID: session.SessionID, PaneID: test.pane, Hook: ipc.HookReport{
					Agent: test.agent, Instance: instance, Reason: test.reason,
				}})
			}
			win.Find(a11y.RoleButton, "需要处理 · 2").Wait()
		}
		for _, test := range cases {
			if got := win.Find(a11y.RoleButton, "标签页 "+string(test.agent)+" · project").Node().Description; got != "终端 · "+test.label {
				t.Fatalf("tab status for %s = %q, want 终端 · %s", test.agent, got, test.label)
			}
		}
		primary.Click()
		primary.WaitState(a11y.Selected)
		win.Move(460, 105)
		save(win, "tree-list-"+appearance)
		if win.Find(a11y.RoleGroup, "Agent 对话顶栏").Count() != 0 {
			t.Fatal("shell tab displayed the Agent header")
		}
		win.Find(a11y.RoleButton, "标签页 codex · project").Click()
		header := win.Find(a11y.RoleGroup, "Agent 对话顶栏")
		if got := header.Bounds().H; got != 36 {
			t.Fatalf("Agent header height = %v, want 36", got)
		}
		win.Find(a11y.RoleRadio, "终端").WaitState(a11y.Checked)
		win.Move(460, 105)
		save(win, "agent-terminal-"+appearance)
		secondary.Click()
		secondary.WaitState(a11y.Selected)
		win.Move(460, 105)
		save(win, "tree-selected-"+appearance)
		chooseMode(win, "卡片")
		secondary.WaitState(a11y.Selected)
		win.Move(460, 105)
		save(win, "tree-cards-"+appearance)
		win.Find(a11y.RoleButton, "折叠侧栏").Click()
		if bounds, expand := search.Bounds(), win.Find(a11y.RoleButton, "展开侧栏").Bounds(); bounds.X < 76 || bounds.X+bounds.W > expand.X {
			t.Fatalf("compact search overlaps the lights or expand button: %v / %v", bounds, expand)
		}
		win.Move(460, 105)
		save(win, "tree-collapsed-"+appearance)
		search.Click()
		win.Find(a11y.RoleDialog, "命令面板").Wait()
		win.Press("Escape")
		win.Find(a11y.RoleButton, "展开侧栏").Click()
		app.Quit()
	}
}
