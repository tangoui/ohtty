package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EFilesWorkbenchTabs(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	for _, appearance := range []string{"light", "dark"} {
		for _, width := range []int{1100, 1440} {
			scenario := fmt.Sprintf("%s-%d", appearance, width)
			t.Run(scenario, func(t *testing.T) {
				home := filesWorkbenchHome(t)
				t.Setenv("TANGO_LAUNCH_BACKGROUND", "0")
				t.Setenv("OHTTY_E2E_WINDOW_WIDTH", fmt.Sprint(width))
				isolateGitWorkbenchTools(t)
				profile, _, client := workspaceFixtureWithState(t, func(string) model.State {
					state := model.NewState()
					state.Settings.Language = i18n.English
					return state
				})
				repo := filepath.Join(home, "repo")
				if err := os.MkdirAll(filepath.Join(repo, "other"), 0700); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"a.go", "b.go", "c.go", "other/d.go"} {
					if err := os.WriteFile(filepath.Join(repo, name), []byte("package fixture\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if out, err := exec.CommandContext(t.Context(), "git", "-C", repo, "init", "-b", "main").CombinedOutput(); err != nil {
					t.Fatalf("git init: %s: %v", out, err)
				}
				session, first := filesWorkbenchTab(t, client, repo, "Tabs fixture")
				var second ipc.Result
				if err := client.Call(t.Context(), ipc.Control{Op: "openInspectionTab", SessionID: session,
					TabKind: model.FilesTab, Inspect: ipc.InspectionRequest{Path: []byte("other"), UseSessionDir: true}}, &second); err != nil {
					t.Fatal(err)
				}
				launch := func() *automation.App {
					return automation.LaunchOptions(t, repositoryRoot, automation.Options{
						Args: []string{"--data-dir", profile, "--appearance", appearance, "--session", session, "--tab", first},
					})
				}
				app := launch()
				win := ohttyWindow(app)
				if got := win.Find(a11y.RoleWindow, "").Bounds().W; got != float32(width) {
					t.Fatalf("width = %v, want %d", got, width)
				}
				tree := func(name string) *automation.Locator { return win.Find(a11y.RoleTreeItem, name) }
				tab := func(name string) *automation.Locator { return win.Find(a11y.RoleTab, name) }
				button := func(name string) *automation.Locator { return win.Find(a11y.RoleButton, name) }
				label := func(name string) *automation.Locator { return win.Find(a11y.RoleText, name) }
				editor := func() *automation.Locator { return win.Find(a11y.RoleTextbox, "File Preview") }
				outerFirst := func() *automation.Locator { return win.FindContains(a11y.RoleTab, "Files · repo") }
				outerSecond := func() *automation.Locator { return win.FindContains(a11y.RoleTab, "Files · other") }
				stash := func(scene string) {
					if dir := os.Getenv("OHTTY_FILES_WB_P1B_EVIDENCE"); dir != "" {
						win.Move(4, 4)
						if scene == "leave" {
							// The accessibility tree is available before the modal finishes fading in.
							time.Sleep(300 * time.Millisecond)
						}
						win.SaveScreenshot(filepath.Join(dir, scene+"-"+scenario+".png"))
					}
				}
				typeDraft := func(contents string) {
					editor().Click()
					win.Press("CmdOrCtrl+End")
					win.Type(contents)
					label("Unsaved changes").Wait()
				}
				tree("a.go").ClickPointer()
				win.Find(a11y.RoleTabList, "File tabs").Wait()
				tab("a.go").WaitState(a11y.Selected)
				tree("b.go").ClickPointer()
				tab("a.go").WaitGone()
				tab("b.go").WaitState(a11y.Selected)
				bounds := tree("b.go").Bounds()
				win.DoubleClick(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
				tree("a.go").ClickPointer()
				tab("b.go").Wait()
				typeDraft("// draft a\n")
				tree("c.go").ClickPointer()
				tab("c.go").WaitState(a11y.Selected)
				stash("tabs")
				hover := tab("a.go").Bounds()
				win.Move(hover.X+hover.W/2, hover.Y+hover.H/2)
				button("Close a.go").Wait()
				tab("b.go").ClickPointer()
				tab("b.go").WaitState(a11y.Selected)
				typeDraft("// draft b\n")
				outerSecond().ClickPointer()
				outerSecond().WaitState(a11y.Selected)
				tree("d.go").ClickPointer()
				tab("d.go").WaitState(a11y.Selected)
				outerFirst().ClickPointer()
				tab("b.go").WaitState(a11y.Selected)
				label("Unsaved changes").Wait()
				button("Refresh Files").Click()
				button("Save All").Wait()
				label("a.go").Wait()
				label("b.go").Wait()
				stash("leave")
				button("Cancel").Click()
				label("Unsaved changes").Wait()
				button("Refresh Files").Click()
				button("Save All").Click()
				waitWorkspaceDisk(t, win, repo, "a.go", "// draft a")
				waitWorkspaceDisk(t, win, repo, "b.go", "// draft b")
				button("Save All").WaitGone()
				tab("a.go").ClickPointer()
				tree("a.go").ClickPointer()
				win.Press("Enter")
				rename := win.Find(a11y.RoleTextbox, "File or Folder Name")
				rename.Type("renamed.go")
				win.Press("Enter")
				tab("renamed.go").WaitState(a11y.Selected)
				tree("renamed.go").Wait()
				button("View Changes").Wait()
				typeDraft("// recover me\n")
				if err := os.Remove(filepath.Join(repo, "renamed.go")); err != nil {
					t.Fatal(err)
				}
				label("File deleted").Nth(1).Wait()
				button("Save As…").Wait()
				tree("renamed.go").WaitGone()
				label("Added").WaitGone()
				button("View Changes").WaitGone()
				stash("deleted")
				button("Save As…").Click()
				win.Find(a11y.RoleTextbox, "New file path within this folder").Wait()
				button("Save").Click()
				tab("renamed-copy.go").WaitState(a11y.Selected)
				waitWorkspaceDisk(t, win, repo, "renamed-copy.go", "// recover me")
				app.Quit()
				app = launch()
				win = ohttyWindow(app)
				tab("renamed-copy.go").WaitState(a11y.Selected)
				tab("b.go").Wait()
				outerSecond().ClickPointer()
				tab("d.go").WaitState(a11y.Selected)
			})
		}
	}
}
