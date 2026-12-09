package window

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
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
					chatColumn(c, func() { w.chatFooter(c, conversation, view, provider, "", false) })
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
			permissions, ok := driver.A11yFind(a11y.RoleButton, "权限模式")
			if !ok {
				t.Fatal("missing permission button")
			}
			p := permissions.Bounds
			driver.Click(geom.Pt(p.X+p.W/2, p.Y+p.H/2))
			driver.Settle()
			if view.composer.modelsOpen {
				t.Fatal("outside click did not close the model panel")
			}
			const fullAccess = "完全访问"
			if _, ok := driver.A11yFind(a11y.RoleButton, fullAccess); ok {
				t.Fatal("dismissing the model panel opened the permission panel")
			}
			click(a11y.RoleButton, "权限模式")
			capture("permissions")
			if _, ok := driver.A11yFind(a11y.RoleDialog, "权限模式"); !ok {
				t.Fatal("the permission picker should open as a panel")
			}
			if row, ok := driver.A11yFind(a11y.RoleButton, "CLI 默认"); !ok || row.States&a11y.Selected == 0 {
				t.Fatal("CLI default should be the selected permission")
			}
			for _, title := range []string{"只读", "工作区写入", fullAccess} {
				if _, ok := driver.A11yFind(a11y.RoleButton, title); !ok {
					t.Fatalf("permission panel is missing %q", title)
				}
			}
			if _, ok := driver.A11yFind(a11y.RoleButton, "只读 · 按需审批"); ok {
				t.Fatal("permission titles should not repeat the approval suffix")
			}
			driver.Click(geom.Pt(15, 40))
			if _, ok := driver.A11yFind(a11y.RoleButton, fullAccess); ok {
				t.Fatal("outside click did not close the permission panel")
			}
			click(a11y.RoleButton, "权限模式")
			driver.Key(input.KeyEscape, 0)
			driver.Settle()
			if _, ok := driver.A11yFind(a11y.RoleButton, fullAccess); ok {
				t.Fatal("Escape did not close the permission panel")
			}
			click(a11y.RoleButton, "权限模式")
			click(a11y.RoleButton, fullAccess)
			if _, ok := driver.A11yFind(a11y.RoleDialog, "确认更改对话权限"); !ok {
				t.Fatal("missing permission confirmation")
			}
			if _, ok := driver.A11yFind(a11y.RoleButton, "工作区写入"); ok {
				t.Fatal("choosing a permission should close the panel")
			}
			capture("confirmation")
			driver.Click(geom.Pt(15, 40))
			if view.composer.confirmOpen {
				t.Fatal("outside click did not cancel the permission confirmation")
			}
			click(a11y.RoleButton, "权限模式")
			click(a11y.RoleButton, fullAccess)
			driver.Key(input.KeyEscape, 0)
			if view.composer.confirmOpen {
				t.Fatal("Escape did not cancel the permission confirmation")
			}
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

func TestChatResponsiveLayout(t *testing.T) {
	for _, size := range []struct {
		name          string
		width, height int
	}{
		{"narrow", 900, 510},
		{"wide", 1680, 720},
	} {
		t.Run(size.name, func(t *testing.T) {
			state, session := conversationTabsFixture(false)
			conversation := state.Conversations["conversation"]
			conversation.Key.AgentID = "claude"
			conversation.CWD = "/test-home/project"
			conversation.Composer = agent.ComposerSelection{Model: "opus", Effort: "medium"}
			state.Conversations[conversation.ID] = conversation
			w := Window{state: state, home: "/test-home", expanded: map[string]bool{session.ID: true}}
			w.showSession(session.ID)
			w.client = &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.ChatComposerV1}}
			view := w.chatView(conversation.ID)
			view.historyClient, view.historyOwner = w.client, conversation.Owner
			view.next = time.Now().Add(time.Hour)
			view.host = &ipc.ChatHostSnapshot{Composer: &agent.ComposerState{
				Models:      []agent.ComposerModel{{ID: "opus", Label: "Opus 5.5"}},
				Permissions: []agent.ComposerOption{{ID: "read-only", Label: "只读"}},
			}}
			view.rows = []agent.ChatEvent{
				{ID: "greeting", Role: "user", Text: "你好", Context: "来源：测试\n附件正文"},
				{ID: "reply", Role: "assistant", Text: "你好！收到，测试正常。"},
				{ID: "other", Role: "user", Text: "请继续。"},
			}
			driver := ui.NewDriver(w.page, ui.DriverOptions{
				Width: float32(size.width), Height: float32(size.height), Accessibility: true, Theme: configuredWorkspaceTheme(false, terminalAppearance{}),
			})
			capture := func(name string) {
				t.Helper()
				if directory := os.Getenv("OHTTY_CHAT_LAYOUT_EVIDENCE"); directory != "" {
					if err := driver.SavePNG(filepath.Join(directory, "chat-after-"+size.name+name+".png")); err != nil {
						t.Fatal(err)
					}
				}
			}
			driver.Settle()
			capture("")
			view.draft = "第一行\n第二行\n第三行\n第四行\n第五行\n第六行\n第七行\n第八行\n第九行"
			driver.Frame()
			driver.Settle()
			capture("-multiline")
			find := func(role a11y.Role, name string) *a11y.Node {
				t.Helper()
				node, ok := driver.A11yFind(role, name)
				if !ok {
					t.Fatalf("missing %q in %s", name, driver.AccessibilityTree().Dump())
				}
				return node
			}
			card := find(a11y.RoleGroup, "编辑消息").Bounds
			timeline := find(a11y.RoleGroup, "聊天消息列表").Bounds
			if card.W != timeline.W || card.X != timeline.X || card.W > 1160 {
				t.Fatalf("composer %v and timeline %v do not share a width", card, timeline)
			}
			if size.name == "wide" && card.W != 1160 || size.name == "narrow" && (card.W < 565 || card.W > 640) {
				t.Fatalf("%s composer width is %v", size.name, card.W)
			}
			tools := find(a11y.RoleGroup, "消息工具").Bounds
			field := find(a11y.RoleTextbox, "聊天消息").Bounds
			if tools.Y < field.Y+field.H || card.Y+card.H-tools.Y-tools.H != 8 {
				t.Fatalf("toolbar %v is not below the field %v and inset by 8 in %v", tools, field, card)
			}
			for _, label := range []string{"附件", "权限模式", "模型和推理强度", "发送"} {
				item := find(a11y.RoleButton, label).Bounds
				if item.Y < tools.Y || item.Y+item.H > tools.Y+tools.H || item.X < tools.X || item.X+item.W > tools.X+tools.W {
					t.Fatalf("toolbar control %q at %v is outside %v", label, item, tools)
				}
			}
			message := find(a11y.RoleText, "你好").Bounds
			attachment := find(a11y.RoleButton, "测试").Bounds
			if gap := attachment.Y - message.Y - message.H; gap < 6 || gap > 8 {
				t.Fatalf("text-to-attachment gap = %v", gap)
			}
			view.draft = ""
			view.rows = nil
			driver.Frame()
			driver.Settle()
			capture("-welcome")
			first := find(a11y.RoleButton, "解释这个目录").Bounds
			last := find(a11y.RoleButton, "写个脚本").Bounds
			if (first.Y == last.Y) != (size.name == "wide") || first.X != card.X || last.X+last.W != card.X+card.W {
				t.Fatalf("welcome cards %v / %v do not follow composer %v", first, last, card)
			}
		})
	}
}

func TestPermissionText(t *testing.T) {
	for _, tc := range []struct {
		option        agent.ComposerOption
		title, detail string
	}{
		{agent.ComposerOption{ID: "read-only", Label: "只读 · 按需审批"}, "只读", "只读文件，改动或联网前先问你"},
		{agent.ComposerOption{ID: "full-access", Label: "完全访问 · 无审批", Dangerous: true}, "完全访问", "不再询问，可改任何文件、运行任何命令"},
		{agent.ComposerOption{ID: "acceptEdits", Label: "自动接受文件编辑"}, "自动接受文件编辑", "直接改文件，运行命令前仍会询问"},
		{agent.ComposerOption{ID: "plan", Label: "Plan", Detail: "Agent-reported detail"}, "Plan", "Agent-reported detail"},
		{agent.ComposerOption{ID: "custom", Label: "Custom · Asks first"}, "Custom", "Asks first"},
	} {
		if title, detail := permissionText(tc.option); title != tc.title || detail != tc.detail {
			t.Errorf("%s: got %q / %q, want %q / %q", tc.option.ID, title, detail, tc.title, tc.detail)
		}
	}
	if got := i18n.Text("chat.permissionFollowsCLI", "mode", "只读"); got != "跟随 CLI 设置 · 现在是只读" {
		t.Errorf("CLI default detail = %q", got)
	}
}
