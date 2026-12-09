package e2e

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EInspectionViews(t *testing.T) {
	profile, _, remote := workspaceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-b", "main")
	git("config", "user.name", "Fixture")
	git("config", "user.email", "fixture@example.invalid")
	git("config", "commit.gpgSign", "false")
	write("sample.go", "package demo\n\nconst Value = \"original\"\n")
	git("add", ".")
	git("commit", "-m", "First commit")
	write("sample.go", "package demo\n\nconst Value = \"staged\"\n")
	git("add", ".")
	write("sample.go", "package demo\n\nconst Value = \"worktree\"\n")
	write("notes.txt", "untracked\n")
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	write("nested/readme.txt", "nested preview")
	var created ipc.Result
	if err := remote.Call(ctx, ipc.Control{Op: "create", Dir: dir, Name: "审查示例", Command: model.Command{Kind: model.Shell}}, &created); err != nil {
		t.Fatal(err)
	}
	otherDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(otherDir, "another.txt"), []byte("another session"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := remote.Call(ctx, ipc.Control{Op: "create", Dir: otherDir, Name: "另一会话", Command: model.Command{Kind: model.Shell}}, nil); err != nil {
		t.Fatal(err)
	}
	stream, err := remote.Attach(ctx, created.PaneID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	binary := filepath.Join(profile, "ohtty-hook")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, repositoryRoot)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build hook command: %v\n%s", err, out)
	}
	launch := func(appearance string) (*automation.App, *automation.Window) {
		app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", appearance)
		return app, ohttyWindow(app)
	}
	app, win := launch("light")
	gitTab := func(w *automation.Window) *automation.Locator { return w.Find(a11y.RoleTab, "Git · main") }
	filesTab := func(w *automation.Window) *automation.Locator {
		return w.Find(a11y.RoleTab, "文件 · "+filepath.Base(dir))
	}
	win.Find(a11y.RoleButton, "审查示例").WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+Shift+G")
	gitTab(win).WaitState(a11y.Selected)
	win.Find(a11y.RoleText, "工作区改动 · 3").Wait()
	win.Find(a11y.RoleText, "已暂存 · 1").Wait()
	win.Find(a11y.RoleButton, "worktree M sample.go").Click()
	win.FindContains(a11y.RoleButton, "@@ -").Wait()
	win.Find(a11y.RoleButton, "staged M sample.go").Click()
	win.FindContains(a11y.RoleButton, "@@ -").Wait()
	win.Find(a11y.RoleButton, "First commit").Click()
	win.Find(a11y.RoleButton, "commit A sample.go").Click()
	win.Find(a11y.RoleTextbox, "Git 差异").WaitState(a11y.ReadOnly)
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "phase3-git-light.png"))
	}
	if _, err := stream.Write([]byte("printf 'refreshed\\n' > result.txt; printf 'PHASE3_TERMINAL\\n'\n")); err != nil {
		t.Fatal(err)
	}
	win.Find(a11y.RoleText, "工作区改动 · 4").Wait()
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	hook := "printf '%s' " + quote("{\"type\":\"agent-turn-complete\",\"turn-id\":\"fixture-turn\",\"last-assistant-message\":\"done\"}") +
		" | " + quote(binary) + " notify codex"
	if _, err := stream.Write([]byte("(sleep 1; printf 'agent output\\n' > agent.txt; " + hook + ") &\n")); err != nil {
		t.Fatal(err)
	}
	win.Find(a11y.RoleText, "工作区改动 · 5").Wait()
	write("manual.txt", "manually refreshed\n")
	win.Find(a11y.RoleButton, "刷新 Git").Click()
	win.Find(a11y.RoleText, "工作区改动 · 6").Wait()
	gitTab(win).WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "另一会话").Click()
	gitTab(win).WaitGone()
	win.Press("CmdOrCtrl+Shift+E")
	win.Find(a11y.RoleTreeItem, "another.txt").Wait()
	gitTab(win).WaitGone()
	win.Find(a11y.RoleButton, "审查示例").Click()
	win.Find(a11y.RoleTextbox, "Git 差异").WaitState(a11y.ReadOnly)
	gitTab(win).WaitState(a11y.Selected)
	win.Find(a11y.RoleButton, "另一会话").Click()
	win.Find(a11y.RoleTreeItem, "another.txt").Wait()
	gitTab(win).WaitGone()
	win.Find(a11y.RoleButton, "审查示例").Click()
	win.Press("CmdOrCtrl+Shift+E")
	nested := win.Find(a11y.RoleTreeItem, "nested")
	nested.Click()
	nested.WaitState(a11y.Expanded)
	nested.WaitState(a11y.Selected)
	win.Press("Left")
	win.Find(a11y.RoleTreeItem, "readme.txt").WaitGone()
	win.Press("Right")
	nested.WaitState(a11y.Expanded)
	win.Press("Space")
	win.Find(a11y.RoleTreeItem, "readme.txt").WaitGone()
	nested.WaitState(a11y.Selected)
	win.Press("Space")
	win.Find(a11y.RoleTreeItem, "readme.txt").Wait()
	win.Press("Left")
	win.Find(a11y.RoleTreeItem, "readme.txt").WaitGone()
	row := nested.Bounds()
	win.DoubleClick(float32(row.X+row.W-12), float32(row.Y+row.H/2))
	nested.WaitState(a11y.Expanded)
	win.Find(a11y.RoleTreeItem, "readme.txt").Click()
	win.Find(a11y.RoleTextbox, "文件预览").Wait()
	win.FindContains(a11y.RoleTreeItem, "sample.go").Click()
	win.Find(a11y.RoleTextbox, "文件预览").Wait()
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "phase3-files-light.png"))
	}
	win.Press("CmdOrCtrl+1")
	waitTerminalText(t, win, "PHASE3_TERMINAL")
	filesTab(win).Click()
	win.Find(a11y.RoleTextbox, "文件预览").Wait()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "outside.txt"), []byte("external directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Write([]byte("cd " + quote(outside) + "\n")); err != nil {
		t.Fatal(err)
	}
	filesTab(win).WaitState(a11y.Selected)
	win.Find(a11y.RoleTreeItem, "sample.go").Wait()
	win.Press("CmdOrCtrl+1")
	win.FindContains(a11y.RoleTab, " · "+filepath.Base(outside)).WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+Shift+E")
	win.Find(a11y.RoleTreeItem, "outside.txt").Wait()
	win.Find(a11y.RoleTextbox, "文件预览").WaitGone()
	filesTab(win).Click()
	win.Find(a11y.RoleTextbox, "文件预览").Wait()
	app.Quit()
	_, dark := launch("dark")
	dark.Find(a11y.RoleTextbox, "文件预览").Wait()
	filesTab(dark).WaitState(a11y.Selected)
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		dark.SaveScreenshot(filepath.Join(evidence, "phase3-files-dark.png"))
	}
	gitTab(dark).Click()
	dark.Find(a11y.RoleTextbox, "Git 差异").WaitState(a11y.ReadOnly)
	gitTab(dark).WaitState(a11y.Selected)
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		dark.SaveScreenshot(filepath.Join(evidence, "phase3-git-dark.png"))
	}
}

func TestE2EFileTreeLargeDirectory(t *testing.T) {
	profile, _, remote := workspaceFixture(t)
	dir := t.TempDir()
	for _, name := range []string{".hidden", "Icon\r"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 120; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.NRGBA{R: 236, G: 241, B: 246, A: 255}), image.Point{}, draw.Src)
	for i, tint := range []color.NRGBA{{R: 47, G: 117, B: 171, A: 255}, {R: 221, G: 104, B: 70, A: 255}, {R: 70, G: 147, B: 110, A: 255}, {R: 149, G: 103, B: 176, A: 255}} {
		x, y := (i%2)*1040, (i/2)*560
		draw.Draw(canvas, image.Rect(x, y, x+240, y+240), image.NewUniform(tint), image.Point{}, draw.Src)
	}
	f, err := os.Create(filepath.Join(dir, "preview.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, canvas); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	var created ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Name: "大型目录", Dir: dir,
		Command: model.Command{Kind: model.Shell}}, &created); err != nil {
		t.Fatal(err)
	}
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--session", created.SessionID, "--appearance", appearance)
		win := ohttyWindow(app)
		if fileTab := win.FindContains(a11y.RoleTab, "文件 · "); fileTab.Count() == 0 {
			win.Press("CmdOrCtrl+Shift+E")
		} else {
			fileTab.Click()
		}
		win.Find(a11y.RoleText, "固定根目录").Wait()
		win.Find(a11y.RoleTreeItem, "Icon\\r").Wait()
		if win.Find(a11y.RoleTreeItem, ".hidden").Count() != 0 {
			t.Fatal("dotfile was shown by default")
		}
		hidden := win.Find(a11y.RoleSwitch, "显示隐藏文件")
		hidden.Click()
		win.Find(a11y.RoleTreeItem, ".hidden").Wait()
		hidden.Click()
		win.Find(a11y.RoleTreeItem, ".hidden").WaitGone()
		bounds := win.Find(a11y.RoleTree, "文件树").Bounds()
		if bounds.H < 450 {
			t.Fatalf("tree does not fill its pane: %v", bounds)
		}
		win.Scroll(float32(bounds.X+45), float32(bounds.Y+100), 0, 8000)
		win.Find(a11y.RoleTreeItem, "file-120").Click()
		win.Find(a11y.RoleText, "空文件").Wait()
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "file-tree-"+appearance+".png"))
		}
		splitter := win.Find(a11y.RoleSeparator, "").Last()
		prior := win.Find(a11y.RoleTree, "文件树").Bounds().W
		target := "53"
		if prior > 400 {
			target = "47"
		}
		splitter.SetValue(target)
		for deadline := time.Now().Add(3 * time.Second); ; {
			got := win.Find(a11y.RoleTree, "文件树").Bounds().W
			if got-prior > 15 || prior-got > 15 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("inspection divider did not resize the tree: %v to %v", prior, got)
			}
			time.Sleep(20 * time.Millisecond)
		}
		win.Find(a11y.RoleTreeItem, "preview.png").Click()
		win.Find(a11y.RoleImage, "preview.png").Wait()
		win.Find(a11y.RoleButton, "100%").Click()
		win.Find(a11y.RoleButton, "适应").Click()
		preview := win.Find(a11y.RoleImage, "preview.png").Bounds()
		win.Move(float32(preview.X+preview.W/2), float32(preview.Y+preview.H/2))
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "t17-files-preview-"+appearance+".png"))
		}
		win.Press("CmdOrCtrl+1")
		app.Quit()
	}
}
