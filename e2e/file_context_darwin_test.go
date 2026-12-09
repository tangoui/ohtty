package e2e

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EFileContextWrites(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			profile, _, remote := workspaceFixture(t)
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "notes"), 0700); err != nil {
				t.Fatal(err)
			}
			session, tab := filesWorkbenchTab(t, remote, root, "文件操作")
			win := launchGitFixtureWindow(t, profile, appearance, session, tab)
			row := func(name string) *automation.Locator { return win.Find(a11y.RoleTreeItem, name) }
			menu := func(name string) *automation.Locator { return win.Find(a11y.RoleMenuItem, name) }
			right := func(name string) {
				b := row(name).Bounds()
				win.RightClick(float32(b.X+b.W/2), float32(b.Y+b.H/2))
			}
			snap := func(label string) {
				if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
					time.Sleep(200 * time.Millisecond) // Capture after the popup's entrance animation.
					win.SaveScreenshot(filepath.Join(evidence, fmt.Sprintf("%s-%s.png", label, appearance)))
				}
			}
			right("notes")
			menu("新文件").Wait()
			snap("folder-menu-write")
			menu("新文件").Click()
			field := win.Find(a11y.RoleTextbox, "文件项目名称")
			field.WaitState(a11y.Focused)
			snap("new-file-inline")
			win.Press("Enter")
			win.FindContains(a11y.RoleText, "名称不能为空").Wait()
			win.Type("draft.md")
			win.Press("Enter")
			row("draft.md").WaitState(a11y.Selected)
			win.Find(a11y.RoleTextbox, "文件预览").Wait()
			right("draft.md")
			menu("创建副本").Wait()
			snap("file-menu-write")
			menu("重命名").Click()
			field.WaitState(a11y.Focused)
			snap("rename-file-inline")
			win.Type("report.md")
			win.Press("Enter")
			row("report.md").WaitState(a11y.Selected)
			row("draft.md").WaitGone()
			contents := []byte("# Fixture\n\nneedle in notes\n")
			if err := os.WriteFile(filepath.Join(root, "notes", "report.md"), contents, 0600); err != nil {
				t.Fatal(err)
			}
			right("report.md")
			menu("创建副本").Click()
			row("report copy.md").WaitState(a11y.Selected)
			right("report.md")
			menu("复制").Click()
			right("notes")
			menu("粘贴").Click()
			row("report copy 2.md").WaitState(a11y.Selected)
			if got, err := os.ReadFile(filepath.Join(root, "notes", "report copy 2.md")); err != nil || string(got) != string(contents) {
				t.Fatalf("pasted file content %q, %v", got, err)
			}
			right("notes")
			menu("在文件夹中查找").Click()
			win.Find(a11y.RoleTextbox, "全文搜索").WaitState(a11y.Focused)
			win.Type("needle")
			win.Press("Enter")
			win.FindContains(a11y.RoleButton, "notes/report.md:3").Click()
			win.Find(a11y.RoleTextbox, "文件预览").Wait()
			right("notes")
			menu("新建文件夹").Click()
			field.WaitState(a11y.Focused)
			win.Type("subfolder")
			win.Press("Enter")
			row("subfolder").WaitState(a11y.Selected)
			right("report copy 2.md")
			menu("删除").Click()
			dialog := win.Find(a11y.RoleDialog, "移到废纸篓？")
			dialog.Wait()
			snap("confirm-trash")
			win.Press("Escape")
			dialog.WaitGone()
			row("report copy 2.md").Wait()
			trashName := "ohtty-" + filepath.Base(profile) + ".txt"
			trashFrom := filepath.Join(root, "notes", trashName)
			account, err := user.Current()
			if err != nil {
				t.Fatal(err)
			}
			// NSFileManager trashes against the macOS account, even with a test HOME.
			trashDestination := filepath.Join(account.HomeDir, ".Trash", trashName)
			if _, err := os.Stat(trashDestination); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("trash fixture destination was not vacant: %v", err)
			}
			t.Cleanup(func() { _ = os.Remove(trashDestination) })
			if err := os.WriteFile(trashFrom, contents, 0600); err != nil {
				t.Fatal(err)
			}
			win.Find(a11y.RoleButton, "刷新文件").Click()
			if !row("notes").Node().States.Has(a11y.Expanded) {
				row("notes").Click()
			}
			right(trashName)
			menu("删除").Click()
			dialog.Wait()
			win.Find(a11y.RoleButton, "移到废纸篓").Click()
			dialog.WaitGone()
			row(trashName).WaitGone()
			if _, err := os.Stat(trashFrom); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("source remains after confirmation: %v", err)
			}
			if got, err := os.ReadFile(trashDestination); err != nil || string(got) != string(contents) {
				t.Fatalf("trash content = %q, %v", got, err)
			}
		})
	}
}

func TestE2EReadOnlyFileContextMenus(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			profile, d, remote := workspaceFixture(t)
			dir := t.TempDir()
			folder := filepath.Join(dir, "notes")
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("git", "-C", dir, "init", "-b", "main").CombinedOutput(); err != nil {
				t.Fatalf("git init: %v: %s", err, out)
			}
			if err := os.WriteFile(filepath.Join(folder, "draft.txt"), []byte("notes\n"), 0600); err != nil {
				t.Fatal(err)
			}
			var created ipc.Result
			if err := remote.Call(t.Context(), ipc.Control{Op: "create", Name: "菜单测试", Dir: dir,
				Command: model.Command{Kind: model.Shell}}, &created); err != nil {
				t.Fatal(err)
			}
			var files ipc.Result
			if err := remote.Call(t.Context(), ipc.Control{Op: "openInspectionTab", SessionID: created.SessionID,
				TabKind: model.FilesTab, Inspect: ipc.InspectionRequest{UseSessionDir: true}}, &files); err != nil {
				t.Fatal(err)
			}
			win := launchGitFixtureWindow(t, profile, appearance, created.SessionID, files.TabID)
			snap := func(name string) {
				if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
					win.SaveScreenshot(filepath.Join(evidence, name+"-"+appearance+".png"))
				}
			}
			right := func(loc *automation.Locator) {
				bounds := loc.Bounds()
				win.RightClick(float32(bounds.X+bounds.W/2), float32(bounds.Y+bounds.H/2))
			}
			menu := func(name string) *automation.Locator { return win.Find(a11y.RoleMenuItem, name) }

			dirRow := win.Find(a11y.RoleTreeItem, "notes")
			right(dirRow)
			menu("在新会话中打开").Wait()
			dirRow.WaitState(a11y.Selected)
			snap("folder-menu")
			win.Press("Escape")
			menu("在新会话中打开").WaitGone()
			dirRow.Click()
			file := win.Find(a11y.RoleTreeItem, "draft.txt")
			file.Click()
			win.Find(a11y.RoleTextbox, "文件预览").Wait()
			win.Press("Shift+F10")
			menu("用默认应用打开").Wait()
			snap("file-menu")
			win.Press("Escape")
			menu("用默认应用打开").WaitGone()

			win.Press("CmdOrCtrl+Shift+G")
			right(win.Find(a11y.RoleButton, "untracked ? draft.txt"))
			menu("在文件页定位").Wait()
			snap("git-file-menu")
			menu("在文件页定位").Click()
			win.FindContains(a11y.RoleTab, "文件 · ").WaitState(a11y.Selected)
			win.Find(a11y.RoleTreeItem, "draft.txt").WaitState(a11y.Selected)
			right(win.Find(a11y.RoleTreeItem, "notes"))
			menu("设为文件页根目录").Click()
			win.Find(a11y.RoleTreeItem, "notes").WaitGone()
			win.Find(a11y.RoleTreeItem, "draft.txt").Wait()
			right(win.Find(a11y.RoleTreeItem, "draft.txt"))
			menu("在新分屏中打开所在目录").Click()
			waitTerminalPanes(t, win, 2)
			var got string
			for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
				state := d.State()
				session := state.Session(created.SessionID)
				tab := session.Tab(created.TabID)
				if tab != nil && len(tab.Panes) == 2 {
					got = tab.Panes[1].CurrentDir
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			want, err := filepath.EvalSymlinks(folder)
			if err != nil || got != want {
				t.Fatalf("opened pane in %q, want %q (%v)", got, want, err)
			}
		})
	}
}
