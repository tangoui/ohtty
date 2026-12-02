package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func captureComposer(t *testing.T, window *automation.Window, state, appearance string) {
	t.Helper()
	if state == "stopping" {
		window.Find(a11y.RoleButton, "停止").Wait()
	}
	if evidence := os.Getenv("OHTTY_COMPOSER_EVIDENCE"); evidence != "" {
		window.SaveScreenshot(filepath.Join(evidence, "native-"+state+"-"+appearance+".png"))
	}
}

func checkE2EChatComposer(t *testing.T, window *automation.Window, appearance string) {
	t.Helper()
	model := window.Find(a11y.RoleButton, "模型和推理强度")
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

	shield := window.Find(a11y.RoleButton, "权限模式")
	shield.Click()
	full := window.Find(a11y.RoleMenuItem, "完全访问 · 无审批")
	full.Wait()
	captureComposer(t, window, "permissions", appearance)
	full.Click()
	window.Find(a11y.RoleDialog, "确认更改对话权限").Wait()
	window.Find(a11y.RoleButton, "取消").Click()
	window.Find(a11y.RoleDialog, "确认更改对话权限").WaitGone()
}
