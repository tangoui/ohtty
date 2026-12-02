package window

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

func TestChatComposerAppearance(t *testing.T) {
	hostname, _ := os.Hostname()
	name := strings.TrimSuffix(hostname, ".local")
	if runtime.GOOS == "darwin" {
		if output, err := exec.Command("/usr/sbin/scutil", "--get", "ComputerName").Output(); err == nil {
			if computerName := strings.TrimSpace(string(output)); computerName != "" {
				name = computerName
			}
		}
	}
	if name == "" {
		name = "本机"
	}
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			palette := theme.Shadcn()
			if appearance == "dark" {
				palette = theme.Shadcn(theme.Dark())
			}
			w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.ChatComposerV1}}}
			conversation := model.Conversation{ID: "fixture", CWD: "/projects/ohtty", Key: model.ConversationKey{AgentID: "claude", HostID: "local"},
				Owner: model.ConversationOwner{Surface: "chat"}}
			provider, _ := agent.Lookup("claude")
			models := []agent.ComposerModel{
				{ID: "opus", Label: "Opus 5.5", Provider: "Anthropic", ModelID: "claude-opus-5-5",
					Efforts: []agent.ComposerOption{{ID: "low", Label: "Low"}, {ID: "medium", Label: "Med"}, {ID: "high", Label: "High"}, {ID: "xhigh", Label: "XHigh"}, {ID: "max", Label: "Max"}},
					Speeds:  []agent.ComposerOption{{ID: "priority", Label: "快速"}, {ID: agent.StandardSpeed, Label: "标准"}}},
				{ID: "fable", Label: "Fable 5", Provider: "Anthropic", ModelID: "claude-fable-5"},
				{ID: "sonnet", Label: "Sonnet 5", Provider: "Anthropic", ModelID: "claude-sonnet-5"},
				{ID: "haiku", Label: "Haiku 5.5", Provider: "Anthropic", ModelID: "claude-haiku-5-5"},
			}
			view := &chatView{host: &ipc.ChatHostSnapshot{Composer: &agent.ComposerState{Models: models,
				Default: agent.ComposerSelection{Model: "opus", Effort: "medium", Permission: "read-only"},
				Current: agent.ComposerSelection{Model: "opus", Effort: "medium", Permission: "read-only"},
				Permissions: []agent.ComposerOption{{ID: "read-only", Label: "只读 · 按需审批"},
					{ID: "workspace-write", Label: "工作区写入 · 按需审批"}, {ID: "full-access", Label: "完全访问 · 无审批", Dangerous: true}}}}}
			const message = "请检查聊天输入框的模型面板"
			view.rows = []agent.ChatEvent{{ID: "user", Role: "user", Text: message}}
			driver := ui.NewDriver(func(c *ui.Context) {
				ui.Column(c, func() {
					w.chatTimeline(c, conversation, view, provider)
					chatColumn(c, func() { w.chatFooter(c, conversation, view, provider) })
				}, layout.Fill())
			}, ui.DriverOptions{Width: 760, Height: 510, Accessibility: true, Theme: palette})
			driver.Settle()
			if _, ok := driver.A11yFind(a11y.RoleGroup, name); !ok {
				t.Fatalf("status line missing computer name %q", name)
			}
			capture := func(state string) {
				t.Helper()
				if directory := os.Getenv("OHTTY_COMPOSER_EVIDENCE"); directory != "" {
					if err := driver.SavePNG(filepath.Join(directory, state+"-"+appearance+".png")); err != nil {
						t.Fatal(err)
					}
				}
			}
			click := func(role a11y.Role, name string) {
				t.Helper()
				node, ok := driver.A11yFind(role, name)
				if !ok {
					t.Fatalf("missing %q in %s", name, driver.AccessibilityTree().Dump())
				}
				driver.Click(geom.Pt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2))
				driver.Settle()
			}
			send, ok := driver.A11yFind(a11y.RoleButton, "发送")
			if !ok || send.States&a11y.Disabled == 0 {
				t.Fatal("empty draft did not disable send")
			}
			capture("idle")
			view.draft = "下一条消息"
			driver.Frame()
			driver.Settle()
			if send, ok := driver.A11yFind(a11y.RoleButton, "发送"); !ok || send.States&a11y.Disabled != 0 {
				t.Fatal("draft did not enable send")
			}
			capture("ready")
			view.draft = ""
			driver.Frame()
			driver.Settle()
			click(a11y.RoleButton, "模型和推理强度")
			if _, ok := driver.A11yFind(a11y.RoleTextbox, "搜索模型"); !ok {
				t.Fatal("model panel failed to open")
			}
			panel, panelOK := driver.A11yFind(a11y.RoleDialog, "模型和推理强度")
			bubble, bubbleOK := driver.A11yFind(a11y.RoleText, message)
			if !panelOK || !bubbleOK || panel.Bounds.Y < bubble.Bounds.Y+bubble.Bounds.H {
				t.Fatalf("model panel obscures the user message: panel=%v message=%v", panel.Bounds, bubble.Bounds)
			}
			if item, ok := driver.A11yFind(a11y.RoleButton, "CLI 默认"); !ok || item.States&a11y.Selected == 0 {
				t.Fatal("CLI default model row is not selected")
			}
			if item, ok := driver.A11yFind(a11y.RoleButton, "Med"); !ok || item.States&a11y.Selected == 0 {
				t.Fatal("CLI default effort is not selected")
			}
			driver.Resize(760, 610)
			driver.Frame()
			driver.Settle()
			capture("models")
			click(a11y.RoleTextbox, "搜索模型")
			driver.Type("claude-fable-5")
			driver.Settle()
			if _, ok := driver.A11yFind(a11y.RoleButton, "Fable 5"); !ok {
				t.Fatal("missing filtered model")
			}
			if _, ok := driver.A11yFind(a11y.RoleButton, "Opus 5.5"); ok {
				t.Fatal("non-matching model remained")
			}
			driver.Click(geom.Pt(15, 40))
			driver.Settle()
			click(a11y.RoleButton, "权限模式")
			capture("permissions")
			click(a11y.RoleMenuItem, "完全访问 · 无审批")
			if _, ok := driver.A11yFind(a11y.RoleDialog, "确认更改对话权限"); !ok {
				t.Fatal("missing permission confirmation")
			}
			capture("confirmation")
			click(a11y.RoleButton, "取消")
			view.host.Working = true
			driver.Frame()
			driver.Settle()
			if _, ok := driver.A11yFind(a11y.RoleButton, "停止"); !ok {
				t.Fatal("missing stop action during a turn")
			}
			capture("stopping")
		})
	}
}
