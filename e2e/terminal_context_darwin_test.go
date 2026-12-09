package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ETerminalContextMenu(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			profile, _, remote := workspaceFixture(t)
			var created ipc.Result
			if err := remote.Call(t.Context(), ipc.Control{Op: "create", Name: "终端菜单", Dir: t.TempDir(),
				Command: model.Command{Kind: model.Shell}}, &created); err != nil {
				t.Fatal(err)
			}
			app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", appearance)
			win := ohttyWindow(app)
			term := win.Find(a11y.RoleTextbox, "Terminal")
			term.WaitState(a11y.Focused)
			menu := func(label string) *automation.Locator { return win.Find(a11y.RoleMenuItem, label) }
			right := func() {
				b := term.Bounds()
				win.RightClick(float32(b.X+b.W/3), float32(b.Y+20))
			}
			right()
			menu("复制").WaitState(a11y.Disabled)
			menu("最大化分屏").WaitState(a11y.Disabled)
			if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
				time.Sleep(200 * time.Millisecond)
				win.SaveScreenshot(filepath.Join(evidence, "terminal-context-"+appearance+".png"))
			}
			menu("全选").Click()
			right()
			if menu("复制").Node().States.Has(a11y.Disabled) {
				t.Fatal("right-click cleared the terminal selection")
			}
			menu("复制").Click()
			for _, id := range []struct{ label, value string }{
				{"复制会话 ID", created.SessionID}, {"复制标签页 ID", created.TabID}, {"复制分屏 ID", created.PaneID},
			} {
				win.Type("read captured; printf 'MENU_ID=%s\\n' \"$captured\"")
				win.Press("Enter")
				win.Press("Shift+F10")
				menu(id.label).Click()
				right()
				menu("粘贴").Click()
				win.Press("Enter")
				waitTerminalText(t, win, "MENU_ID="+id.value)
			}
			right()
			menu("向右拆分终端").Click()
			waitTerminalPanes(t, win, 2)
			focused := win.Locate(automation.Query{Role: "textbox", Name: "Terminal", States: []string{"focused"}})
			focused.Wait()
			win.Press("Shift+F10")
			menu("最大化分屏").Click()
			waitTerminalPanes(t, win, 1)
			win.Press("Shift+F10")
			menu("还原分屏").Click()
			waitTerminalPanes(t, win, 2)
			win.Press("Shift+F10")
			menu("关闭分屏").Click()
			win.Find(a11y.RoleDialog, "关闭分屏？").Wait()
			win.Find(a11y.RoleButton, "关闭分屏").Click()
			waitTerminalPanes(t, win, 1)
			b := term.Bounds()
			win.Move(float32(b.X+b.W-12), float32(b.Y+5))
			button := win.Find(a11y.RoleButton, "左右分").Bounds()
			if button.Y < 38 || !strings.Contains(win.Dump(), "左右分") {
				t.Fatalf("split controls were not inside the terminal: %+v", button)
			}
		})
	}
}
