package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EAIToolManagement(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" {
		t.Skip("set TANGO_E2E=1")
	}
	dir := t.TempDir()
	fixture := filepath.Join(dir, "npm")
	marker := filepath.Join(dir, "installed")
	t.Setenv("OHTTY_FIXTURE_TOOL_MARKER", marker)
	if err := os.WriteFile(fixture, []byte("#!/bin/sh\nif [ \"$1\" = \"install\" ]; then printf done > \"$OHTTY_FIXTURE_TOOL_MARKER\"; printf 'OHTTY-TOOL-INSTALL\\n'; fi\n"), 0700); err != nil {
		t.Fatal(err)
	}
	login := filepath.Join(dir, "login")
	if err := os.WriteFile(login, []byte("#!/bin/sh\nif [ \"$1\" = '-l' ]; then printf '\\nohtty-login-path=%s\\n' \"${PATH%%:*}\"; else exec /bin/sh \"$@\"; fi\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SHELL", login)
	profile, _, remote := workspaceFixture(t)
	var created ipc.Result
	if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: dir, Name: "Tools fixture", Command: model.Command{Kind: model.Shell}}, &created); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", profile)
	win := ohttyWindow(app)
	win.Press("CmdOrCtrl+,")
	win.Find(a11y.RoleButton, "设置 AI 工具").Click()
	field := win.Find(a11y.RoleTextbox, "筛选 AI 工具")
	field.Click()
	win.Type("openclaude")
	win.Find(a11y.RoleButton, "安装 OpenClaude").Click()
	confirm := win.Find(a11y.RoleButton, "确认并打开终端")
	confirm.Wait()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("install ran before confirmation: %v", err)
	}
	confirm.Click()
	waitTerminalText(t, win, "OHTTY-TOOL-INSTALL")
	if data, err := os.ReadFile(marker); err != nil || string(data) != "done" {
		t.Fatalf("fake npm: %q %v", data, err)
	}
}
