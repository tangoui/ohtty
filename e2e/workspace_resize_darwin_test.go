package e2e

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EFreeResize(t *testing.T) {
	const (
		sessionID = "fixture-resize-chat"
		tabID     = "fixture-resize-tab"
		chatID    = "fixture-resize-conversation"
	)
	root, daemon, remote := workspaceFixtureWithState(t, func(dir string) model.State {
		state := model.NewState()
		state.Conversations = map[string]model.Conversation{chatID: {
			ID: chatID, CWD: dir, Title: "检查侧栏宽度与长标题省略是否生效",
			Key:   model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "fixture"},
			Owner: model.ConversationOwner{Surface: "chat", Instance: chatID},
		}}
		state.Sessions = []model.Session{{ID: sessionID, Name: "侧栏与对话", Dir: dir, HostID: "local", ActiveTab: tabID, Tabs: []model.Tab{
			{ID: tabID, Kind: model.ChatTab, ConversationID: chatID},
		}}}
		state.Attention.Publish(model.AttentionEvent{HostID: "local", SessionID: sessionID, PaneID: tabID,
			TabID: tabID, Reason: model.Done, Source: "codex", At: time.Now()}, true)
		return state
	})
	t.Setenv("TANGO_LAUNCH_BACKGROUND", "1")

	call := func(request ipc.Control) ipc.Result {
		t.Helper()
		var result ipc.Result
		if err := remote.Call(t.Context(), request, &result); err != nil || result.Error != "" {
			t.Fatalf("%s: %v %s", request.Op, err, result.Error)
		}
		return result
	}
	shell := call(ipc.Control{Op: "create", Name: "终端分屏", Dir: root, Command: model.Command{Kind: model.Shell}})
	right := call(ipc.Control{Op: "split", SessionID: shell.SessionID, PaneID: shell.PaneID, Direction: model.Across})
	call(ipc.Control{Op: "split", SessionID: shell.SessionID, PaneID: right.PaneID, Direction: model.Down})

	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance, "--session", sessionID, "--tab", tabID)
			win := ohttyWindow(app)
			bar := win.Find(a11y.RoleSeparator, "侧栏宽度")
			win.Find(a11y.RoleGroup, "Agent 对话顶栏").Wait()
			expand := win.Find(a11y.RoleButton, "展开 侧栏与对话")
			if expand.Count() > 0 {
				expand.Click()
			}
			row := win.FindContains(a11y.RoleButton, "标签页 检查侧栏宽度")
			menu := win.FindContains(a11y.RoleButton, "聊天形态菜单")
			menu.Wait()
			capture := func(name string) {
				if evidence := os.Getenv("OHTTY_T45_EVIDENCE"); evidence != "" {
					win.SaveScreenshot(filepath.Join(evidence, appearance+"-"+name+".png"))
				}
			}
			drag := func(divider *automation.Locator, x, y float32) {
				b := divider.Bounds()
				win.Drag(b.X+b.W/2, b.Y+b.H/2, x, y)
			}
			reset := func(divider *automation.Locator) {
				b := divider.Bounds()
				win.DoubleClick(b.X+b.W/2, b.Y+b.H/2)
			}
			checkSidebar := func(name string, minX, maxX float32, compact bool) {
				t.Helper()
				var left float32
				for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
					left = bar.Bounds().X
					if left >= minX && left <= maxX {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("%s sidebar: %.0f, want %.0f–%.0f", name, left, minX, maxX)
					}
				}
				m, r := menu.Bounds(), row.Bounds()
				if m.X < r.X || m.X+m.W > r.X+r.W-2 || m.X+m.W > left-5 || (m.W < 30) != compact {
					t.Fatalf("%s sidebar clipped menu: row %+v, button %+v, divider x=%.0f", name, r, m, left)
				}
				capture("sidebar-" + name)
			}
			checkSidebar("default", 249, 251, false)
			drag(bar, 10, 200)
			checkSidebar("narrow", 179, 181, true)
			menu.Click()
			win.Find(a11y.RoleMenuItem, "继续用聊天").Wait()
			win.Press("Escape")
			drag(bar, 700, 200)
			checkSidebar("wide", 685, 705, false)
			app.Quit()

			app = automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance, "--session", sessionID, "--tab", tabID)
			win = ohttyWindow(app)
			bar = win.Find(a11y.RoleSeparator, "侧栏宽度")
			if x := bar.Bounds().X; x < 685 || x > 705 {
				t.Fatalf("sidebar width after relaunch: %.0f", x)
			}
			reset(bar)
			row = win.FindContains(a11y.RoleButton, "标签页 检查侧栏宽度")
			menu = win.FindContains(a11y.RoleButton, "聊天形态菜单")
			checkSidebar("default", 249, 251, false)

			win.Find(a11y.RoleButton, "终端分屏").Click()
			waitTerminalPanes(t, win, 3)
			across := win.Find(a11y.RoleSeparator, "左右分屏")
			down := win.Find(a11y.RoleSeparator, "上下分屏")
			drag(across, 400, across.Bounds().Y+35)
			drag(down, down.Bounds().X+20, 190)
			waitRatios := func(reset bool) {
				t.Helper()
				for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
					state := daemon.State()
					node := state.Session(shell.SessionID).Tab(shell.TabID).Root
					a, b := math.Abs(node.Ratio-.5), math.Abs(node.Second.Ratio-.5)
					if reset && a < .001 && b < .001 || !reset && a > .1 && b > .1 {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("daemon ratios %.3f, %.3f, reset %v", node.Ratio, node.Second.Ratio, reset)
					}
				}
			}
			waitRatios(false)
			db, err := store.Open(filepath.Join(root, "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			saved, err := db.LoadForRecovery()
			if err != nil {
				t.Fatal(err)
			}
			node := saved.Session(shell.SessionID).Tab(shell.TabID).Root
			if math.Abs(node.Ratio-.5) <= .1 || math.Abs(node.Second.Ratio-.5) <= .1 {
				t.Fatalf("split ratios not persisted: %.3f / %.3f", node.Ratio, node.Second.Ratio)
			}
			capture("terminal-splits")
			reset(across)
			reset(down)
			waitRatios(true)
			app.Quit()
		})
	}
}
