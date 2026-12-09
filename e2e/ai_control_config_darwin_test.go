package e2e

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestAIControlMCPConfig(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	root, err := os.MkdirTemp("/private/tmp", "t53-cfg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	home, profile := filepath.Join(root, "home"), filepath.Join(root, "data")
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	t.Setenv("TMPDIR", root)
	for _, path := range []string{profile, os.Getenv("CODEX_HOME"), os.Getenv("CLAUDE_CONFIG_DIR")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	state := model.NewState()
	state.Settings.Language = i18n.Chinese
	db, err := store.Open(filepath.Join(profile, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Save(state); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "ohtty")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "tango_dev", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build ohtty: %v\n%s", err, out)
	}
	endpoint, err := ipc.NewProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	service := exec.Command(binary, "exec-clean", binary, "daemon", "--data-dir", profile)
	service.Stderr = os.Stderr
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := reapFixtureDaemon(t, service, endpoint)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	for {
		if remote, err := client.Dial(ctx, endpoint); err == nil {
			remote.Close()
			break
		}
		select {
		case <-stopped:
			t.Fatal("MCP configuration fixture daemon exited")
		case <-ctx.Done():
			t.Fatal("MCP configuration fixture daemon did not become ready")
		case <-time.After(30 * time.Millisecond):
		}
	}
	app := automation.Launch(t, binary, "window", "--data-dir", profile, "--settings")
	defer app.Quit()
	win := ohttyWindow(app)
	win.Find(a11y.RoleButton, "设置 AI 控制").Click()

	for _, fixture := range []struct {
		name     string
		path     string
		contents []byte
	}{
		{"Claude Code", filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), ".claude.json"), []byte("{\"mcpServers\": {\"fixture\":{\"command\":\"fixture\"}}}\n")},
		{"Codex", filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), []byte("# user setting\nmodel = 'fixture'\n")},
	} {
		if err := os.WriteFile(fixture.path, fixture.contents, 0600); err != nil {
			t.Fatal(err)
		}
		win.Find(a11y.RoleButton, "预览接入 "+fixture.name).Click()
		confirm := win.Find(a11y.RoleButton, "确认写入")
		confirm.WaitState(a11y.Focusable)
		if got, _ := os.ReadFile(fixture.path); !bytes.Equal(got, fixture.contents) {
			t.Fatalf("%s preview changed its config: %s", fixture.name, got)
		}
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" && fixture.name == "Codex" {
			win.SaveScreenshot(filepath.Join(evidence, "ai-control-mcp-preview.png"))
		}
		confirm.Click()
		waitAIConfig(t, fixture.path, func(data []byte) bool {
			return bytes.Contains(data, []byte("OHTTY_MCP_MANAGED")) && bytes.Contains(data, []byte(profile))
		})
		win.Find(a11y.RoleButton, "查看配置").Click()
		win.Find(a11y.RoleButton, "完成").Click()
		win.Find(a11y.RoleButton, "预览移除 "+fixture.name).Click()
		win.Find(a11y.RoleButton, "确认写入").Click()
		waitAIConfig(t, fixture.path, func(data []byte) bool { return bytes.Equal(data, fixture.contents) })
	}
}

func waitAIConfig(t *testing.T, path string, match func([]byte) bool) {
	t.Helper()
	var data []byte
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		data, _ = os.ReadFile(path)
		if match(data) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("configuration did not reach expected contents: %s", data)
}
