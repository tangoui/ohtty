package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ETabBarScrollAndRename(t *testing.T) {
	root, _, remote := workspaceFixture(t)
	call := func(control ipc.Control) ipc.Result {
		t.Helper()
		var result ipc.Result
		if err := remote.Call(t.Context(), control, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	shell := model.Command{Kind: model.Shell}
	session := call(ipc.Control{Op: "create", Dir: root, Name: "Scroll fixture", Command: shell})
	last := session.TabID
	for i := 1; i <= 12; i++ {
		if i != 1 {
			last = call(ipc.Control{Op: "createTab", SessionID: session.SessionID, Command: shell}).TabID
		}
		call(ipc.Control{Op: "renameTab", SessionID: session.SessionID, TabID: last, Name: fmt.Sprintf("Shell %02d", i)})
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", session.SessionID)
	win := ohttyWindow(app)
	list := win.Find(a11y.RoleTabList, "会话标签")
	find := func(name string) *automation.Locator { return win.Find(a11y.RoleTab, name) }
	jump := func(name string) {
		t.Helper()
		win.Find(a11y.RoleButton, "全部打开的标签").Click()
		win.Find(a11y.RoleMenuItem, name).Click()
		find(name).WaitState(a11y.Selected)
	}
	assertVisible := func(name string) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); ; {
			tab, viewport := find(name).Bounds(), list.Bounds()
			if tab.X >= viewport.X && tab.X+tab.W <= viewport.X+viewport.W+1 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("tab %q bounds %v are outside %v", name, tab, viewport)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	jump("Shell 12")
	assertVisible("Shell 12")
	lastTab := find("Shell 12")
	start := lastTab.Bounds()
	viewport := list.Bounds()
	x, y := viewport.X+viewport.W-30, viewport.Y+viewport.H-2
	win.Move(x, y)
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "tabbar-scroll-fixed.png"))
	}
	win.Drag(x, y, x-35, y)
	if got := lastTab.Bounds().X; got <= start.X {
		t.Fatalf("drag moved last tab from %v to %v", start.X, got)
	}

	jump("Shell 01")
	assertVisible("Shell 01")
	first := find("Shell 01")
	before := first.Bounds()
	win.Scroll(before.X+20, before.Y+10, 26, 0)
	after := first.Bounds()
	if after.X >= before.X {
		t.Fatalf("horizontal gesture moved first tab from %v to %v", before.X, after.X)
	}
	win.Scroll(before.X+20, before.Y+10, 0, 27)
	if got := first.Bounds().X; got >= after.X {
		t.Fatalf("vertical wheel moved first tab from %v to %v", after.X, got)
	}

	win.Find(a11y.RoleButton, "新建标签页").Click()
	active := win.Locate(automation.Query{Role: "tab", States: []string{"selected"}})
	name := win.FindContains(a11y.RoleTab, " · ").WaitState(a11y.Selected).Name
	assertVisible(name)
	field := win.Find(a11y.RoleTextbox, "标签页名称")
	rename := func(value string) {
		t.Helper()
		bounds := active.Bounds()
		win.DoubleClick(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
		field.WaitState(a11y.Focused)
		win.Type(value)
	}
	rename("重新命名后的测试终端")
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "tabbar-rename-fixed.png"))
	}
	win.Press("Escape")
	field.WaitGone()
	find(name).WaitState(a11y.Selected)
	rename("Enter 保存")
	win.Press("Enter")
	field.WaitGone()
	find("Enter 保存").WaitState(a11y.Selected)
	rename("失焦保存")
	// Scroll to the first tab through the overflow selector, while the rename
	// is in progress. The save and selection share the normal client queue.
	jump("Shell 01")
	jump("失焦保存")
}
