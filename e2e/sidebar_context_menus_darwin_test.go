package e2e

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ESidebarContextMenus(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			profile, daemon, remote := workspaceFixtureWithState(t, func(dir string) model.State {
				state := model.NewState()
				state.SSHHosts = []model.SSHHost{
					{ID: "host", Name: "验收主机", User: "tester", Host: "example.invalid", Port: 22, Auth: "agent"},
				}
				pane := model.Pane{ID: "ssh-pane", Status: model.Exited, Command: model.Command{Kind: model.Shell}}
				tab := model.Tab{ID: "ssh-tab", Kind: model.SSHTab, HostID: "host", Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}}
				state.Sessions = []model.Session{
					{ID: "ssh-session", Name: "远程终端", HostID: "local", Dir: dir, GroupID: model.Ungrouped, Tabs: []model.Tab{tab}, ActiveTab: tab.ID},
				}
				return state
			})
			call := func(req ipc.Control) ipc.Result {
				t.Helper()
				var result ipc.Result
				if err := remote.Call(t.Context(), req, &result); err != nil {
					t.Fatal(err)
				}
				return result
			}
			call(ipc.Control{Op: "createGroup", Name: "验收分组"})
			group := daemon.State().Groups[0].ID
			session := call(ipc.Control{Op: "create", Name: "验收会话", GroupID: group, Dir: t.TempDir(), Command: model.Command{Kind: model.Shell}})
			destination := call(ipc.Control{Op: "create", Name: "目标会话", GroupID: group, Dir: t.TempDir(), Command: model.Command{Kind: model.Shell}})
			call(ipc.Control{Op: "renameTab", SessionID: session.SessionID, TabID: session.TabID, Name: "验收标签"})
			app := automation.LaunchOptions(t, repositoryRoot, automation.Options{
				Args: []string{"--data-dir", profile, "--appearance", appearance, "--session", session.SessionID},
				Env:  []string{"HOME=" + profile, "CLAUDE_CONFIG_DIR=" + filepath.Join(profile, "claude"), "CODEX_HOME=" + filepath.Join(profile, "codex"), "SSH_AUTH_SOCK="},
			})
			win := ohttyWindow(app)
			menu := func(label string) *automation.Locator { return win.Find(a11y.RoleMenuItem, label) }
			right := func(row, first, screenshot string) {
				t.Helper()
				b := win.Find(a11y.RoleButton, row).Bounds()
				x, y := b.X+b.W/3, b.Y+b.H/2
				win.RightClick(x, y)
				item := menu(first).Bounds()
				if math.Abs(float64(item.X-x)) > 12 || math.Abs(float64(item.Y-y)) > 14 {
					t.Fatalf("%s menu opens at %+v for click (%v, %v)", row, item, x, y)
				}
				if evidence := os.Getenv("OHTTY_T58_EVIDENCE"); evidence != "" && screenshot != "" {
					// The semantics tree exposes the menu before its fade-in finishes.
					time.Sleep(300 * time.Millisecond)
					win.SaveScreenshot(filepath.Join(evidence, screenshot+"-"+appearance+".png"))
				}
			}
			win.Find(a11y.RoleButton, "展开 验收会话").Click()
			right("标签页 验收标签", "打开", "tab")
			menu("向右拆分终端").Click()
			panes := win.Locate(automation.Query{Role: "button", Name: "^分屏 ", Match: "regexp"})
			panes.First().Wait()
			right(panes.First().Node().Name, "聚焦", "pane")
			menu("最大化分屏").Click()
			waitTerminalPanes(t, win, 1)
			right(panes.First().Node().Name, "聚焦", "")
			menu("还原分屏").Click()
			waitTerminalPanes(t, win, 2)

			right("验收会话", "新建标签", "session")
			menu("关闭会话").Click()
			confirmSession := win.Find(a11y.RoleDialog, "关闭会话？")
			confirmSession.Wait()
			win.Find(a11y.RoleButton, "取消").Click()
			confirmSession.WaitGone()
			right("分组 验收分组", "重命名分组", "group")
			menu("删除分组").Click()
			confirmGroup := win.Find(a11y.RoleDialog, "删除分组？")
			confirmGroup.Wait()
			win.Find(a11y.RoleButton, "取消").Click()
			confirmGroup.WaitGone()

			right("主机 验收主机", "连接", "host")
			menu("编辑主机…").Wait()
			win.Press("Escape")
			menu("编辑主机…").WaitGone()

			b := win.Find(a11y.RoleButton, "分组 验收分组").Bounds()
			win.RightClick(b.X+20, b.Y+320)
			menu("新建分组").Wait()
			win.Press("Escape")
			menu("新建分组").WaitGone()

			if appearance == "light" {
				state := daemon.State()
				if state.Session(session.SessionID).Pane(session.PaneID) == nil {
					t.Fatal("cancelling closed the source session")
				}
				win.Find(a11y.RoleTextbox, "Terminal").First().Click()
				win.Type("t58_moved=alive")
				win.Press("Enter")
				right("标签页 验收标签", "打开", "")
				move := menu("移到其他会话").Bounds()
				win.Move(move.X+move.W/2, move.Y+move.H/2)
				menu("目标会话").Click()
				win.Find(a11y.RoleButton, "目标会话").WaitState(a11y.Selected)
				state = daemon.State()
				moved := state.Session(destination.SessionID).Tab(session.TabID)
				if state.Session(session.SessionID) != nil || moved == nil || len(moved.Panes) != 2 {
					t.Fatalf("move lost the split or left the source session open: %+v", moved)
				}
				win.Find(a11y.RoleTextbox, "Terminal").First().Click()
				win.Type("printf 'T58-RESULT:%s\\n' \"$t58_moved\"")
				win.Press("Enter")
				waitTerminalText(t, win, "T58-RESULT:alive")
			}
		})
	}
}
