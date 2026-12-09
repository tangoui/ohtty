package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

func TestAgentToolBadgesFitBeforeActions(t *testing.T) {
	previous := i18n.Current()
	t.Cleanup(func() { i18n.SetCurrent(previous) })
	for _, language := range []i18n.Language{i18n.Chinese, i18n.English} {
		t.Run(string(language), func(t *testing.T) {
			i18n.SetCurrent(language)
			w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.ChatV1}}}
			tool, _ := agent.Lookup("codex")
			item := agent.Inventory{Tool: tool, GUI: agent.Instance{Path: "/bin/codex"}}
			driver := ui.NewDriver(func(c *ui.Context) {
				w.agentToolRow(c, item, agentToolOperation{})
			}, ui.DriverOptions{Width: 640, Height: 100, Accessibility: true, Theme: configuredWorkspaceTheme(false, terminalAppearance{})})
			driver.Settle()
			find := func(role a11y.Role, label string) a11y.Rect {
				t.Helper()
				node, ok := driver.A11yFind(role, label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return node.Bounds
			}
			terminal := find(a11y.RoleText, i18n.Text("chat.surfaceTerminal"))
			chat := find(a11y.RoleText, i18n.Text("chat.surfaceChat"))
			docs := find(a11y.RoleButton, i18n.Text("agentTools.toolDocs", "tool", tool.Name))
			if terminal.X+terminal.W >= chat.X || chat.X+chat.W >= docs.X {
				t.Fatalf("overlapping tool row: terminal=%+v chat=%+v docs=%+v", terminal, chat, docs)
			}
		})
	}
}
