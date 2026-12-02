package e2e

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func captureComposer(t *testing.T, window *automation.Window, state, appearance string) {
	t.Helper()
	if state == "stopping" {
		window.Find(a11y.RoleButton, "停止").Wait()
	}
	if evidence := os.Getenv("OHTTY_COMPOSER_EVIDENCE"); evidence != "" {
		time.Sleep(450 * time.Millisecond)
		window.SaveScreenshot(filepath.Join(evidence, "native-"+state+"-"+appearance+".png"))
	}
}

func checkE2EChatComposer(t *testing.T, window *automation.Window, appearance string) {
	t.Helper()
	model := window.Find(a11y.RoleButton, "模型和推理强度")
	shield := window.Find(a11y.RoleButton, "权限模式")
	shieldBounds := shield.Bounds()
	model.Click()
	search := window.Find(a11y.RoleTextbox, "搜索模型")
	search.Wait()
	window.Find(a11y.RoleButton, "Fixture One").Wait()
	captureComposer(t, window, "models", appearance)
	search.Click()
	window.Type("fixture-two")
	window.Find(a11y.RoleButton, "Fixture Two").Wait()
	window.Find(a11y.RoleButton, "Fixture One").WaitGone()
	window.Press("Escape")
	search.WaitGone()

	full := window.Find(a11y.RoleMenuItem, "完全访问 · 无审批")
	model.Click()
	search.Wait()
	window.Click(shieldBounds.X+shieldBounds.W/2, shieldBounds.Y+shieldBounds.H/2)
	search.WaitGone()
	if full.Count() != 0 {
		t.Fatal("dismissing the model panel opened the permission menu")
	}

	shield.Click()
	full.Wait()
	captureComposer(t, window, "permissions", appearance)
	window.Click(12, 100)
	full.WaitGone()
	shield.Click()
	full.Wait()
	window.Press("Escape")
	full.WaitGone()

	confirm := window.Find(a11y.RoleDialog, "确认更改对话权限")
	shield.Click()
	full.Wait()
	full.Click()
	confirm.Wait()
	captureComposer(t, window, "permission-confirmation", appearance)
	window.Click(12, 100)
	confirm.WaitGone()
	shield.Click()
	full.Wait()
	full.Click()
	confirm.Wait()
	window.Press("Escape")
	confirm.WaitGone()
}
