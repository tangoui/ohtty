package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

func TestWorkingAgentSpins(t *testing.T) {
	var w Window
	pane := model.Pane{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Shell}, Foreground: "claude", Working: true}
	if got := w.appearance(pane); !got.working || got.label != i18n.Text("sidebar.working") {
		t.Fatalf("working agent appearance = %+v", got)
	}
	idle := pane
	idle.Working = false
	if got := w.appearance(idle); got.working {
		t.Fatal("an agent between turns should not spin")
	}
	w.attention.Latest = map[string]model.AttentionEvent{"p": {Reason: model.Approval, Unread: true}}
	if got := w.appearance(pane); got.working || !got.waiting {
		t.Fatalf("an approval should replace the spinner: %+v", got)
	}
	w.attention.Latest["p"] = model.AttentionEvent{Reason: model.Done, Unread: true}
	if got := w.appearance(pane); got.working {
		t.Fatal("an unread result should show before the spinner")
	}
	w.attention.Latest["p"] = model.AttentionEvent{Reason: model.Done}
	if got := w.appearance(pane); !got.working {
		t.Fatal("a read result from an earlier turn hid the running turn")
	}

	conversation := "c"
	w.chats = map[string]*chatView{conversation: {host: &ipc.ChatHostSnapshot{Working: true}}}
	chat := conversationTab{tab: model.Tab{ID: "chat", Kind: model.ChatTab, ConversationID: conversation}}
	if got := w.conversationStatus(chat); !got.working {
		t.Fatalf("a replying chat should spin: %+v", got)
	}

	d := ui.NewDriver(func(c *ui.Context) { sidebarStatusMarker(c, w.appearance(pane)) }, ui.DriverOptions{Width: 100, Height: 40, Accessibility: true})
	d.Frame()
	if node, ok := d.A11yFind(a11y.RoleStatus, ""); !ok || node.States&a11y.Busy == 0 {
		t.Fatal("the status marker did not draw a spinner for a working agent")
	}
}
