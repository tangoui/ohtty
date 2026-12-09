package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ECommandPaletteAgents(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" {
		t.Skip("set TANGO_E2E=1")
	}
	bin := t.TempDir()
	gemini := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 0.41.2; else echo 'GEMINI_PALETTE_TEST'; exec /bin/sleep 60; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "gemini"), []byte(gemini), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SHELL", "/bin/zsh")
	for _, fixture := range []struct {
		language                       i18n.Language
		picker, option, claude, gemini string
	}{
		{i18n.English, "New tab", "New Agent…", "New Claude Code", "New Gemini CLI"},
		{i18n.Chinese, "新建标签页", "新建 Agent…", "新建 Claude Code", "新建 Gemini CLI"},
	} {
		t.Run(string(fixture.language), func(t *testing.T) {
			profile, _, remote := workspaceFixtureWithState(t, func(string) model.State {
				state := model.NewState()
				state.Settings.Language = fixture.language
				return state
			})
			if err := remote.Call(t.Context(), ipc.Control{
				Op: "create", Dir: t.TempDir(), Name: "Palette fixture", Command: model.Command{Kind: model.Shell},
			}, nil); err != nil {
				t.Fatal(err)
			}
			app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", "light")
			win := ohttyWindow(app)
			win.Find(a11y.RoleButton, "Palette fixture").Click()
			open := func() {
				win.Press("CmdOrCtrl+K")
				win.Find(a11y.RoleOption, fixture.option).Wait()
			}
			open()
			win.Find(a11y.RoleOption, fixture.claude).WaitGone()
			win.Find(a11y.RoleOption, fixture.gemini).WaitGone()
			win.Find(a11y.RoleOption, fixture.option).Click()
			picker := win.Find(a11y.RoleDialog, fixture.picker)
			picker.Wait()
			win.Press("Escape")
			picker.WaitGone()
			open()
			win.Type("claude")
			win.Find(a11y.RoleOption, fixture.claude).WaitState(a11y.Selected)
			win.Press("CmdOrCtrl+A")
			win.Type("gemini")
			win.Find(a11y.RoleOption, fixture.gemini).WaitState(a11y.Selected)
			win.Press("Enter")
			waitTerminalText(t, win, "GEMINI_PALETTE_TEST")
		})
	}
}
