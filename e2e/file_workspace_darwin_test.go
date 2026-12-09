package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EFileWorkspace(t *testing.T) {
	profile, _, remote := workspaceFixtureWithState(t, func(string) model.State {
		state := model.NewState()
		state.Settings.Language = i18n.English
		return state
	})
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, contents string) {
				t.Helper()
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			git := func(args ...string) {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false"}, args...)...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			write(".gitignore", "ignored/\n")
			write("ignored/secret.txt", "needle")
			write("docs/readme.txt", "Workspace notes\nFind the needle here.\nAnother needle.\n")
			write("example.go", "package demo\n\n// Search for the needle.\nconst Title = \"Foxtrot\"\n")
			write("locked.txt", "Read only\n")
			if err := os.Chmod(filepath.Join(dir, "locked.txt"), 0444); err != nil {
				t.Fatal(err)
			}
			git("init", "-b", "main")
			git("add", ".")
			git("commit", "-m", "Fixture")
			sessionName := "File workspace " + appearance
			if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: dir, Name: sessionName, Command: model.Command{Kind: model.Shell}}, nil); err != nil {
				t.Fatal(err)
			}
			app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", appearance)
			defer app.Quit()
			win := ohttyWindow(app)
			win.Find(a11y.RoleButton, sessionName).Click()
			win.Press("CmdOrCtrl+Shift+E")
			filter := win.Find(a11y.RoleTextbox, "Filter files by name")
			filter.Wait()
			filter.Type("rdm")
			win.Press("Enter")
			win.FindContains(a11y.RoleButton, "readme.txt").Wait()
			edit := win.Find(a11y.RoleTextbox, "File Preview")
			edit.Wait()
			screenshot := func(name string) {
				if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
					win.SaveScreenshot(filepath.Join(evidence, name+"-"+appearance+".png"))
				}
			}
			screenshot("file-filter")

			win.Press("CmdOrCtrl+P")
			win.Find(a11y.RoleTextbox, "Quick open files").Type("exg")
			win.FindContains(a11y.RoleButton, "example.go").Wait()
			screenshot("quick-open")
			win.Press("Enter")
			win.Find(a11y.RoleText, "example.go").Wait()
			win.Press("CmdOrCtrl+Shift+F")
			box := win.Find(a11y.RoleTextbox, "Search in files")
			box.Type("nee[d]le")
			win.Find(a11y.RoleButton, "Use regular expression").Click()
			win.Find(a11y.RoleButton, "Match whole word").Click()
			box.Click()
			win.Press("Enter")
			hit := win.FindContains(a11y.RoleButton, "// Search for the needle.")
			hit.Wait()
			win.FindContains(a11y.RoleButton, "Find the needle here.").Wait()
			screenshot("search-in-files")
			hit.Click()

			edit.Click()
			win.Press("CmdOrCtrl+F")
			win.Find(a11y.RoleTextbox, "Find in file").Wait()
			win.Find(a11y.RoleButton, "Close find").Click()
			win.Press("CmdOrCtrl+Alt+F")
			win.Find(a11y.RoleTextbox, "Find in file").Type("Foxtrot")
			win.Find(a11y.RoleTextbox, "Replace with").Type("Echo")
			win.Find(a11y.RoleButton, "Replace all").Click()
			win.Find(a11y.RoleText, "Unsaved changes").Wait()
			win.Find(a11y.RoleButton, "Close find").Click()
			win.Press("CmdOrCtrl+Z")
			win.Find(a11y.RoleText, "Unsaved changes").WaitGone()
			win.Press("CmdOrCtrl+Shift+Z")
			win.Find(a11y.RoleText, "Unsaved changes").Wait()
			win.Press("CmdOrCtrl+S")
			waitWorkspaceDisk(t, win, dir, "example.go", "Echo")

			write("example.go", "package demo\n\n// Clean external edit\nconst Title = \"Echo\"\n")
			win.Press("CmdOrCtrl+F")
			find := win.Find(a11y.RoleTextbox, "Find in file")
			find.Click()
			win.Press("CmdOrCtrl+A")
			win.Type("Clean external edit")
			win.Find(a11y.RoleText, "Matches · 1").Wait()
			win.Find(a11y.RoleButton, "Close find").Click()
			edit.Click()
			win.Press("CmdOrCtrl+End")
			win.Type("\n// Local edit")
			win.Find(a11y.RoleText, "Unsaved changes").Wait()
			write("example.go", "package demo\n\n// Agent edit\n")
			win.Find(a11y.RoleButton, "View differences").Wait()
			screenshot("external-change")
			win.Find(a11y.RoleButton, "View differences").Click()
			win.Find(a11y.RoleButton, "Reload from disk").Click()
			win.Find(a11y.RoleText, "Unsaved changes").WaitGone()

			edit.Click()
			win.Type("// Try switching away")
			win.Find(a11y.RoleText, "Unsaved changes").Wait()
			win.Press("CmdOrCtrl+W")
			win.Find(a11y.RoleButton, "Cancel").Click()
			win.Find(a11y.RoleText, "Unsaved changes").Wait()
			win.Press("CmdOrCtrl+W")
			win.Find(a11y.RoleButton, "Discard All").Click()
			edit.WaitGone()

			win.Press("CmdOrCtrl+Shift+E")
			filter.Wait()
			filter.Type("locked")
			win.FindContains(a11y.RoleButton, "locked.txt").Wait()
			win.Press("Enter")
			win.Find(a11y.RoleText, "Read-only · No write permission").Wait()
		})
	}
}

func waitWorkspaceDisk(t *testing.T, win *automation.Window, dir, name, want string) {
	t.Helper()
	until := time.Now().Add(12 * time.Second)
	for time.Now().Before(until) {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil && strings.Contains(string(data), want) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("%s on disk does not contain %q\n%s", name, want, win.Dump())
}
