package e2e

import (
	"bytes"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EPTYHostReportsEffectivePalette(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	root, err := os.MkdirTemp("", "oh-color-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "ohtty")
	if output, err := exec.Command("go", "build", "-tags", "tango_dev", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v\n%s", err, output)
	}
	daemon := exec.Command(binary, "daemon", "--data-dir", root)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = daemon.Process.Kill()
		_ = daemon.Wait()
	}()
	var remote *client.Client
	for deadline := time.Now().Add(8 * time.Second); ; {
		remote, err = client.Dial(t.Context(), profile)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Millisecond)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", "light")
	win := ohttyWindow(app)
	defer remote.Close()
	defer remote.Call(t.Context(), ipc.Control{Op: "shutdownAll"}, nil)
	win.Find(a11y.RoleButton, "＋ 新建会话").Click()
	win.Find(a11y.RoleTextbox, "搜索 AI 工具").WaitState(a11y.Focused)
	win.Press("Enter")
	term := win.Find(a11y.RoleTextbox, "Terminal")
	term.WaitState(a11y.Focused)
	probe := func(want, result string) {
		t.Helper()
		win.Type("stty -echo -icanon min 0 time 10; printf '\\033]11;?\\007'; reply=$(dd bs=1 count=25 2>/dev/null); stty sane; printf '\\nENV=:%s:%s:%s\\n' \"$COLORFGBG\" \"$TERM\" \"$COLORTERM\"; case \"$reply\" in *" + want + "*) printf '%s%s\\n' '" + result[:len(result)/2] + "' '" + result[len(result)/2:] + "';; *) printf '%s' \"$reply\" | od -An -v -tx1;; esac")
		win.Press("Enter")
		waitTerminalText(t, win, result)
	}
	probe("fafa/fafa/fafa", "HOST_LIGHT_OK")
	waitTerminalText(t, win, "ENV=:0;15:xterm-256color:truecolor")

	win.Find(a11y.RoleButton, "设置菜单").Click()
	win.Find(a11y.RoleMenuItem, "设置…").Click()
	win.Find(a11y.RoleButton, "设置 外观").Click()
	win.Find(a11y.RoleButton, "Catppuccin Latte").Click()
	win.Find(a11y.RoleButton, "Catppuccin Latte").WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "返回应用").Click()
	term.WaitState(a11y.Focused)
	probe("efef/f1f1/f5f5", "HOST_RECOLORED_OK")
}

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
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", mode, "--session", session.SessionID)
		win := ohttyWindow(app)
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
		win.Find(a11y.RoleMenuItem, "设置…").Click()
		win.Find(a11y.RoleButton, "设置 外观").Click()
		if selectSize := win.Find(a11y.RoleCombobox, "终端字号").Node(); selectSize.Value != "16 px" {
			t.Fatalf("legacy 16 px setting = %+v", selectSize)
		}
		if mode == "dark" {
			win.Find(a11y.RoleButton, "Dracula").Click()
			win.Find(a11y.RoleButton, "Dracula").WaitState(a11y.Selected)
		}
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "appearance-"+mode+".png"))
		}
		win.Find(a11y.RoleButton, "＋ 新建").Click()
		win.Find(a11y.RoleTextbox, "配色名称").Wait()
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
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
			if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
				win.SaveScreenshot(filepath.Join(evidence, "terminal-dracula.png"))
			}
		}
		app.Quit()
	}
}

func TestE2ESSHHostAppearance(t *testing.T) {
	root, daemon, remote := workspaceFixture(t)
	host := model.SSHHost{ID: "prod", Name: "prod-01", Host: "192.0.2.21", User: "deploy", Port: 2222, Auth: "agent", DefaultDir: "/srv/app"}
	if err := remote.Call(t.Context(), ipc.Control{Op: "saveSSHHost", SSHHost: host}, nil); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"light", "dark"} {
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", mode)
		win := ohttyWindow(app)
		win.Find(a11y.RoleButton, "设置菜单").Click()
		win.Find(a11y.RoleMenuItem, "设置…").Click()
		win.Find(a11y.RoleButton, "设置 主机").Click()
		win.Find(a11y.RoleButton, "编辑 prod-01").Click()
		toggle := win.Find(a11y.RoleSwitch, "标为生产环境")
		palette := win.Find(a11y.RoleCombobox, "单独终端配色")
		for deadline := time.Now().Add(3 * time.Second); ; {
			save := win.Find(a11y.RoleButton, "保存").Bounds()
			right := save.X + save.W
			if right <= float32(win.Info().Width-12) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("host drawer never moved inside the window, save button ends at %v", right)
			}
			time.Sleep(25 * time.Millisecond)
		}
		if mode == "light" {
			win.Find(a11y.RoleButton, "主机颜色 · 蓝色").Click()
			toggle.Click()
			palette.Click()
			win.Find(a11y.RoleOption, "Nord").Click()
		}
		toggle.WaitState(a11y.Checked)
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "host-appearance-"+mode+".png"))
		}
		win.Find(a11y.RoleButton, "保存").Click()
		palette.WaitGone()
		state := daemon.State()
		expected := host
		expected.Production, expected.Color, expected.TerminalScheme = true, "#2563eb", "nord"
		got := state.SSHHost(host.ID)
		if got == nil || got.Port != expected.Port || got.User != expected.User || got.DefaultDir != expected.DefaultDir ||
			got.Color != expected.Color || got.Production != expected.Production || got.TerminalScheme != expected.TerminalScheme {
			t.Fatalf("stored host = %+v", got)
		}
		app.Quit()
	}
}
