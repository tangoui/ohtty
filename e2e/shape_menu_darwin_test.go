package e2e

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EShapeMenuCompact(t *testing.T) {
	isolateT54Home(t)
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			root, _, _ := workspaceFixtureWithState(t, func(dir string) model.State {
				state := model.NewState()
				state.SSHHosts = []model.SSHHost{{
					ID: "ssh", Name: "开发主机", Host: "127.0.0.1", Port: 2222, User: "tester", Auth: "agent",
				}}
				state.Conversations = map[string]model.Conversation{
					"conversation": {
						ID: "conversation", CWD: dir, Title: "测试对话",
						Key:   model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "fixture"},
						Owner: model.ConversationOwner{Surface: "chat", Instance: "conversation"},
					},
				}
				state.Sessions = []model.Session{{
					ID: "work", Name: "演示会话", Dir: dir, HostID: "local", ActiveTab: "chat",
					Tabs: []model.Tab{
						{ID: "chat", Kind: model.ChatTab, ConversationID: "conversation"},
						{ID: "ssh-tab", Kind: model.SSHTab, HostID: "ssh", Name: "开发主机",
							Panes: []model.Pane{{ID: "remote-pane", Status: model.Exited, Command: model.Command{Kind: model.Shell}}},
							Root:  &model.Node{PaneID: "remote-pane"}},
					},
				}}
				return state
			})
			app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance, "--session", "work", "--tab", "chat")
			win := ohttyWindow(app)
			if expand := win.Find(a11y.RoleButton, "展开 演示会话"); expand.Exists() {
				expand.Click()
			}
			sidebar := win.Find(a11y.RoleButton, "测试对话 · 聊天形态菜单")
			top := win.FindContains(a11y.RoleButton, "终端形态菜单")
			for _, pair := range []struct {
				button, parent *automation.Locator
			}{
				{sidebar, win.Find(a11y.RoleButton, "标签页 测试对话")},
				{top, win.Find(a11y.RoleTab, "开发主机")},
			} {
				button, parent := pair.button.Bounds(), pair.parent.Bounds()
				if button.H != 20 || button.W >= 64 ||
					button.Y-parent.Y != (parent.H-button.H)/2 ||
					button.X < parent.X || button.X+button.W > parent.X+parent.W {
					t.Fatalf("%q is not compact and centered: button=%+v parent=%+v", pair.button.Name(), button, parent)
				}
			}
			t54Screenshot(win, appearance, "shape-menus")
			sidebar.Click()
			win.Find(a11y.RoleMenuItem, "继续用聊天").Wait()
			win.Press("Escape")
			top.Click()
			win.Find(a11y.RoleMenuItem, "打开远程文件").Wait()
		})
	}
}
