package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EPolishThemes(t *testing.T) {
	root, _, remote := workspaceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var working, failed ipc.Result
	for _, fixture := range []struct {
		name, command string
		result        *ipc.Result
	}{
		{"ohssh 界面打磨", "printf 'ohssh workspace\\n'; exec /bin/zsh -f", &working},
		{"数据库迁移测试", "exit 7", &failed},
	} {
		err := remote.Call(ctx, ipc.Control{Op: "create", Name: fixture.name, Dir: dir, Command: model.Command{Kind: model.Custom, Text: fixture.command}}, fixture.result)
		if err != nil {
			t.Fatal(err)
		}
	}
	var right ipc.Result
	if err := remote.Call(ctx, ipc.Control{Op: "split", SessionID: working.SessionID, PaneID: working.PaneID, Direction: model.Across}, &right); err != nil {
		t.Fatal(err)
	}
	if err := remote.Call(ctx, ipc.Control{Op: "split", SessionID: working.SessionID, PaneID: right.PaneID, Direction: model.Down}, nil); err != nil {
		t.Fatal(err)
	}
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, ".", "--data-dir", root, "--session", working.SessionID, "--appearance", appearance)
		win := app.Window("ohssh")
		win.FindContains(a11y.RoleNone, "3 个分屏").Wait()
		failed := win.Find(a11y.RoleButton, "数据库迁移测试")
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(failed.Node().Description, "失败 · 退出 7") {
			if time.Now().After(deadline) {
				t.Fatal("missing failed session status")
			}
			time.Sleep(30 * time.Millisecond)
		}
		win.FindContains(a11y.RoleText, " · ⎇ main").Wait()
		waitTerminalText(t, win, "ohssh workspace")
		if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "polish-"+appearance+".png"))
		}
		app.Quit()
	}
}
