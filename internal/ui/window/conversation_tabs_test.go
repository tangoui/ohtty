package window

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/terminal"
)

const testNativeID = "0184aae7-fae2-4a24-9b04-85afe3ab7052"

func conversationTabsFixture(split bool) (model.State, model.Session) {
	session := model.Session{ID: "work", HostID: "local", Dir: "/workspace", ActiveTab: "chat"}
	pane := model.Pane{ID: "pane", Agent: model.Codex, AgentID: testNativeID, AgentProfile: "primary", ConversationID: "conversation",
		Command: model.Command{Kind: model.Codex}, Status: model.Exited, LastCommand: "codex"}
	terminal := model.Tab{ID: "terminal", Kind: model.TerminalTab, Panes: []model.Pane{pane}, Root: &model.Node{PaneID: pane.ID}}
	if split {
		terminal.Panes = append(terminal.Panes, model.Pane{ID: "shell", Command: model.Command{Kind: model.Shell}, LastCommand: "zsh", Status: model.Running})
		terminal.Root = &model.Node{ID: "split", Direction: model.Across, Ratio: 0.5, First: &model.Node{PaneID: "pane"}, Second: &model.Node{PaneID: "shell"}}
	}
	session.Tabs = []model.Tab{terminal, {ID: "git", Kind: model.GitTab, Name: "Git"},
		{ID: "chat", Kind: model.ChatTab, ConversationID: "conversation"}}
	state := model.NewState()
	state.Sessions = []model.Session{session}
	state.Conversations = map[string]model.Conversation{"conversation": {ID: "conversation", CWD: session.Dir,
		Title: "修复续接", Key: model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "primary", NativeID: testNativeID},
		Owner: model.ConversationOwner{Surface: "chat", Instance: "writer", Generation: 1}}}
	return state, session
}

func TestConversationTabsFollowSelectedFormInPlace(t *testing.T) {
	state, session := conversationTabsFixture(false)
	for _, active := range []string{"chat", "terminal", "chat"} {
		entries := conversationTabs(state, session, active)
		if len(entries) != 2 || entries[0].tab.ID != active || entries[1].tab.ID != "git" {
			t.Fatalf("form %s projected in wrong order: %+v", active, entries)
		}
		if entries[0].id != "conversation:conversation" || !slices.Equal(entries[0].members(), []string{"terminal", "chat"}) {
			t.Fatalf("lost stable ID or physical tabs: %+v", entries[0])
		}
	}
}

func TestConversationTabsKeepSplitContainerAndOneConversation(t *testing.T) {
	state, session := conversationTabsFixture(true)
	entries := conversationTabs(state, session, "terminal")
	if len(entries) != 2 || !entries[0].split || len(entries[0].children) != 2 || entries[0].children[0].group == nil {
		t.Fatalf("terminal form must stay inside its split: %+v", entries)
	}
	entries = conversationTabs(state, session, "chat")
	if len(entries) != 3 || len(entries[0].children) != 2 || entries[0].children[0].group != nil ||
		entries[2].tab.ID != "chat" || entries[2].group.terminal.pane.ID != "pane" {
		t.Fatalf("chat form must retain its split and its destination: %+v", entries)
	}
}

func TestConversationTabsRequireScopedIdentity(t *testing.T) {
	state, session := conversationTabsFixture(false)
	session.Tabs[0].Panes[0].ConversationID = ""
	session.Tabs[0].Panes[0].AgentProfile = "other"
	if entries := conversationTabs(state, session, "chat"); len(entries) != 3 {
		t.Fatalf("matched across CLI profiles: %+v", entries)
	}
	session.Tabs[0].Panes[0].AgentProfile = "primary"
	if entries := conversationTabs(state, session, "chat"); len(entries) != 2 {
		t.Fatalf("exact native identity did not match: %+v", entries)
	}
	session.Tabs[0].Panes[0].AgentID = ""
	if entries := conversationTabs(state, session, "chat"); len(entries) != 3 {
		t.Fatalf("merged an unresolved terminal: %+v", entries)
	}
}

func TestConversationTabAppearanceAndHeader(t *testing.T) {
	for _, style := range []struct {
		name string
		dark bool
		mode sidebarMode
	}{
		{"light-compact", false, sidebarList},
		{"dark-compact", true, sidebarList},
		{"light-cards", false, sidebarCards},
		{"dark-cards", true, sidebarCards},
	} {
		t.Run(style.name, func(t *testing.T) {
			state, session := conversationTabsFixture(false)
			session.Name = "ohtty"
			session.Tabs[0].Panes[0].Status = model.Running
			state.Sessions[0] = session
			w := Window{state: state, expanded: map[string]bool{session.ID: true}}
			w.showSession(session.ID)
			w.setSidebarMode(style.mode)
			w.setSidebarDensity(style.mode == sidebarList)
			view := w.chatView("conversation")
			view.rows = []agent.ChatEvent{
				{ID: "user", Role: "user", Text: "继续修复标签切换后续接的问题。"},
				{ID: "assistant", Role: "assistant", Text: "我已把对话和分屏关联起来。现在切到终端再回来，仍能接着这一轮。"},
			}
			view.draftLoaded = true
			view.host = &ipc.ChatHostSnapshot{NativeID: testNativeID}
			w.attention.Latest = map[string]model.AttentionEvent{
				"chat": {Reason: model.Done, Unread: true},
				"pane": {Reason: model.Answer, Unread: true},
			}
			driver := ui.NewDriver(w.page, ui.DriverOptions{Width: 1070, Height: 570, Accessibility: true,
				Theme: configuredWorkspaceTheme(style.dark, terminalAppearance{})})
			driver.Settle()
			find := func(role a11y.Role, name string) *a11y.Node {
				t.Helper()
				node, ok := driver.A11yFind(role, name)
				if !ok {
					t.Fatalf("missing %s\n%s", name, driver.AccessibilityTree().Dump())
				}
				return node
			}
			click := func(role a11y.Role, name string) {
				t.Helper()
				node := find(role, name)
				driver.Click(geom.Pt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2))
				driver.Settle()
			}
			capture := func(name string) {
				t.Helper()
				if dir := os.Getenv("OHTTY_T34_PHASE_TWO_EVIDENCE"); dir != "" {
					if err := driver.SavePNG(filepath.Join(dir, style.name+"-"+name+".png")); err != nil {
						t.Fatal(err)
					}
				}
			}
			assertForm := func(shape string) {
				t.Helper()
				top := find(a11y.RoleTab, "修复续接")
				left := find(a11y.RoleButton, "标签页 修复续接")
				if !top.States.Has(a11y.Selected) || !left.States.Has(a11y.Selected) || !strings.HasPrefix(top.Description, shape+" ·") {
					t.Fatalf("selection missing for %s: %v %v", shape, top, left)
				}
				if !slices.Equal(w.tabs.ids, []string{w.view.tab, "git"}) {
					t.Fatalf("key navigation includes hidden shapes: %v", w.tabs.ids)
				}
			}
			assertForm("聊天")
			capture("01-chat")
			if header := find(a11y.RoleGroup, "Agent 对话顶栏"); header.Bounds.H != 32 {
				t.Fatalf("header height = %v, want 32", header.Bounds.H)
			}
			if radio := find(a11y.RoleRadio, "聊天").Bounds; radio.H > tabPillHeight {
				t.Fatalf("header control height = %v, want at most the %v tab height", radio.H, tabPillHeight)
			}
			find(a11y.RoleRadio, "聊天")
			shape := find(a11y.RoleButton, "修复续接 · 聊天形态菜单").Bounds
			row := find(a11y.RoleButton, "标签页 修复续接").Bounds
			if shape.H != 20 || shape.Y-row.Y != (row.H-shape.H)/2 {
				t.Fatalf("shape menu must be 20 px and centered in the sidebar row: button=%+v row=%+v", shape, row)
			}

			// Supply the ownership update that the handoff RPC broadcasts, while
			// exercising the real segments and selection with an offline UI driver.
			entry := w.state.Conversations["conversation"]
			entry.Owner = model.ConversationOwner{Surface: "terminal", Instance: "pane", Generation: 2}
			w.state.Conversations[entry.ID] = entry
			driver.Frame()
			click(a11y.RoleRadio, "终端")
			if w.view.pane != "pane" {
				t.Fatalf("terminal segment selected pane %q", w.view.pane)
			}
			term := conversationFixtureTerminal(t, "Codex · 修复续接\r\n\r\n已接续同一个对话。\r\n")
			w.terms = map[string]*paneView{"pane": {term: term, source: newPaneSource(t.Context(), "pane")}}
			driver.Frame()
			driver.Settle()
			assertForm("终端")
			capture("03-terminal")

			entry.Owner = model.ConversationOwner{Surface: "chat", Instance: "writer-2", Generation: 3}
			w.state.Conversations[entry.ID] = entry
			driver.Frame()
			click(a11y.RoleRadio, "聊天")
			assertForm("聊天")
			capture("04-back-to-chat")
		})
	}
}

type conversationFixtureConn struct {
	done chan struct{}
	once sync.Once
}

func (*conversationFixtureConn) Resize(int, int, int, int) error { return nil }
func (*conversationFixtureConn) Write(b []byte) (int, error)     { return len(b), nil }
func (c *conversationFixtureConn) Read([]byte) (int, error) {
	<-c.done
	return 0, io.EOF
}
func (c *conversationFixtureConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return nil
}

func conversationFixtureTerminal(t *testing.T, output string) *terminal.Terminal {
	t.Helper()
	term := terminal.New(terminal.Options{Conn: &conversationFixtureConn{done: make(chan struct{})}})
	term.Lock().Write([]byte(output))
	term.Unlock()
	t.Cleanup(func() { _ = term.Close() })
	return term
}

func TestConversationCloseKeepsOtherForm(t *testing.T) {
	state, session := conversationTabsFixture(false)
	w := Window{state: state, view: selection{session: session.ID, tab: "chat"}}
	if got := w.closedTabFallback(session, []string{"chat"}); got != "terminal" {
		t.Fatalf("closing chat should fall back to terminal, got %q", got)
	}
	if got := w.closedTabFallback(session, []string{"chat", "terminal"}); got != "" {
		t.Fatalf("batch close must close both forms, got %q", got)
	}
	w.view.tab = "terminal"
	if got := w.closedTabFallback(session, []string{"terminal"}); got != "chat" {
		t.Fatalf("closing terminal should fall back to chat, got %q", got)
	}
}

func TestConversationSplitAppearance(t *testing.T) {
	state, session := conversationTabsFixture(true)
	session.Name = "ohtty"
	session.Tabs[0].Panes[0].Status = model.Running
	state.Sessions[0] = session
	value := state.Conversations["conversation"]
	value.Owner = model.ConversationOwner{Surface: "terminal", Instance: "pane", Generation: 2}
	state.Conversations[value.ID] = value
	w := Window{state: state, expanded: map[string]bool{session.ID: true}}
	w.showSession(session.ID)
	w.activateTabLocally("terminal")
	driver := ui.NewDriver(w.page, ui.DriverOptions{Width: 1070, Height: 570, Accessibility: true,
		Theme: configuredWorkspaceTheme(false, terminalAppearance{})})
	attach := func() {
		for _, pane := range session.Tabs[0].Panes {
			if w.terms == nil {
				w.terms = make(map[string]*paneView)
			}
			term := conversationFixtureTerminal(t, "$ git status\r\nOn branch feat/agent-sessions\r\n")
			if pane.ID == "pane" {
				term.Lock().Write([]byte("\r\nCodex · 已接续同一个对话。\r\n"))
				term.Unlock()
			}
			w.terms[pane.ID] = &paneView{term: term, source: newPaneSource(t.Context(), pane.ID)}
		}
	}
	capture := func(name string) {
		t.Helper()
		driver.Frame()
		driver.Settle()
		if dir := os.Getenv("OHTTY_T34_PHASE_TWO_EVIDENCE"); dir != "" {
			if err := driver.SavePNG(filepath.Join(dir, name+".png")); err != nil {
				t.Fatal(err)
			}
		}
	}
	attach()
	capture("split-01-terminal")
	if _, ok := driver.A11yFind(a11y.RoleTab, "分屏终端"); !ok {
		t.Fatal("split container disappeared")
	}
	if _, ok := driver.A11yFind(a11y.RoleTab, value.Title); ok {
		t.Fatal("terminal conversation duplicated its split container")
	}
	if _, ok := driver.A11yFind(a11y.RoleButton, "标签页 "+value.Title); !ok {
		t.Fatal("missing conversation under the split")
	}
	value.Owner = model.ConversationOwner{Surface: "chat", Instance: "writer", Generation: 3}
	w.state.Conversations[value.ID] = value
	w.activateTabLocally("chat")
	capture("split-02-chat")
	if _, ok := driver.A11yFind(a11y.RoleButton, "分屏 分屏 1"); !ok {
		t.Fatal("original pane became unreachable")
	}
	if _, ok := driver.A11yFind(a11y.RoleTab, value.Title); !ok {
		t.Fatal("chat lost its own tab")
	}
}
