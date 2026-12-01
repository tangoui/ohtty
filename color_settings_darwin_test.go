package main

import (
	"bytes"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ETerminalAppearance(t *testing.T) {
	root, _, remote := workspaceFixture(t)
	if err := os.WriteFile(filepath.Join(root, "window.json"), []byte(`{"terminalFontSize":16,"sidebarWidth":270}`), 0600); err != nil {
		t.Fatal(err)
	}
	var session ipc.Result
	err := remote.Call(t.Context(), ipc.Control{Op: "create", Name: "Colors", Dir: root, Command: model.Command{Kind: model.Shell}}, &session)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"light", "dark"} {
		app := automation.Launch(t, ".", "--data-dir", root, "--appearance", mode, "--session", session.SessionID)
		win := ohsshWindow(app)
		term := win.Find(a11y.RoleTextbox, "Terminal")
		terminalColor := func() color.RGBA {
			t.Helper()
			box := term.Bounds()
			frame, err := png.Decode(bytes.NewReader(win.Screenshot()))
			if err != nil {
				t.Fatal(err)
			}
			// The screenshot is scaled to the screen's backing density.
			scale := float32(frame.Bounds().Dx()) / float32(win.Info().Width)
			x, y := int((box.X+box.W-22)*scale), int((box.Y+box.H-22)*scale)
			return color.RGBAModel.Convert(frame.At(x, y)).(color.RGBA)
		}
		if mode == "light" {
			term.Wait()
		}
		win.Find(a11y.RoleButton, "设置菜单").Click()
		win.Find(a11y.RoleMenuItem, "设置").Click()
		win.Find(a11y.RoleButton, "设置 外观").Click()
		if selectSize := win.Find(a11y.RoleCombobox, "终端字号").Node(); selectSize.Value != "16 px" {
			t.Fatalf("legacy 16 px setting = %+v", selectSize)
		}
		if mode == "dark" {
			win.Find(a11y.RoleButton, "Dracula").Click()
			win.Find(a11y.RoleButton, "Dracula").WaitState(a11y.Selected)
		}
		if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "appearance-"+mode+".png"))
		}
		win.Find(a11y.RoleButton, "＋ 新建").Click()
		win.Find(a11y.RoleTextbox, "配色名称").Wait()
		if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "editor-"+mode+".png"))
		}
		if mode == "light" {
			name := win.Find(a11y.RoleTextbox, "配色名称")
			name.Click()
			win.Press("CmdOrCtrl+A")
			win.Type("自定义浅色")
			win.Find(a11y.RoleButton, "保存").Click()
			win.Find(a11y.RoleButton, "自定义浅色").WaitState(a11y.Selected)
		} else {
			win.Find(a11y.RoleButton, "取消").Click()
			win.Find(a11y.RoleButton, "自定义浅色").Wait()
		}
		win.Find(a11y.RoleButton, "返回应用").Click()
		if mode == "dark" {
			for deadline := time.Now().Add(2 * time.Second); ; {
				actual := terminalColor()
				if actual == (color.RGBA{0x28, 0x2a, 0x36, 0xff}) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("live terminal color = %v, want Dracula background", actual)
				}
				time.Sleep(30 * time.Millisecond)
			}
			if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
				win.SaveScreenshot(filepath.Join(evidence, "terminal-dracula.png"))
			}
		}
		app.Quit()
	}
}
