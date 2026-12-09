package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ECodexIdentification(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	output, err := exec.CommandContext(t.Context(), "go", "env", "GOCACHE", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	cache, modules, ok := strings.Cut(strings.TrimSpace(string(output)), "\n")
	if !ok {
		t.Fatalf("go env did not report both cache directories: %q", output)
	}
	t.Setenv("GOCACHE", cache)
	t.Setenv("GOMODCACHE", modules)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("SSH_AUTH_SOCK", "")
	started := time.Now().Add(-10 * time.Second).UTC()
	const missing = "12345678-1234-4567-8901-123456789abc"
	root, d, _ := workspaceFixtureWithDaemon(t, func(dir string) model.State {
		writeCodexFixtureRollout(t, os.Getenv("CODEX_HOME"), dir, "修复侧栏标签", "22345678-1234-4567-8901-123456789abc", started.Add(time.Second))
		writeCodexFixtureRollout(t, os.Getenv("CODEX_HOME"), dir, "整理终端布局", "32345678-1234-4567-8901-123456789abc", started.Add(2*time.Second))
		pane := model.Pane{ID: "codex-pane", Status: model.Exited, Command: model.Command{Kind: model.AgentTool, AgentName: "codex"},
			Agent: model.Codex, AgentID: missing, AgentStartedAt: started, AgentDirectory: dir, CurrentDir: dir}
		tab := model.Tab{ID: "codex-tab", Kind: model.TerminalTab, Name: "Codex 验收", Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}}
		state := model.NewState()
		state.Sessions = []model.Session{{ID: "codex-session", Name: "Codex 验收", HostID: "local", Dir: dir, ActiveTab: tab.ID, Tabs: []model.Tab{tab}}}
		return state
	}, func(db *store.Store, profile ipc.Profile) (*daemon.Daemon, error) {
		return daemon.OpenHosted(db, profile)
	})
	app := automation.LaunchOptions(t, repositoryRoot, automation.Options{
		Args: []string{"--data-dir", root, "--session", "codex-session", "--appearance", "light"},
		Env:  []string{"HOME=" + home, "CODEX_HOME=" + os.Getenv("CODEX_HOME"), "CLAUDE_CONFIG_DIR=" + os.Getenv("CLAUDE_CONFIG_DIR"), "SSH_AUTH_SOCK="},
	})
	win := ohttyWindow(app)
	win.Find(a11y.RoleButton, "展开 Codex 验收").Click()
	tab := win.Find(a11y.RoleButton, "标签页 Codex 验收").Bounds()
	win.RightClick(tab.X+tab.W/3, tab.Y+tab.H/2)
	win.Find(a11y.RoleMenuItem, "分叉对话").Click()
	dialog := win.Find(a11y.RoleDialog, "识别 Codex 对话")
	dialog.Wait()
	win.Find(a11y.RoleButton, "重新识别").Click()
	win.Locate(automation.Query{Role: "button", Name: "从最近对话中选择", States: []string{"!disabled"}}).Click()
	win.FindContains(a11y.RoleButton, "修复侧栏标签").Wait()
	win.FindContains(a11y.RoleButton, "整理终端布局").Wait()
	state := d.State()
	if got := state.Session("codex-session").Pane("codex-pane").AgentID; got != "" {
		t.Fatalf("ambiguous terminal retained or guessed ID %q", got)
	}
	if evidence := os.Getenv("OHTTY_T62_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "codex-fork-choose-recent.png"))
	}
}

func writeCodexFixtureRollout(t *testing.T, root, cwd, title, id string, started time.Time) {
	t.Helper()
	dir := filepath.Join(root, "sessions", started.Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-"+started.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	if err = encoder.Encode(map[string]any{"type": "session_meta", "payload": map[string]any{
		"cwd": cwd, "id": id, "originator": "codex-tui", "timestamp": started,
	}}); err != nil {
		t.Fatal(err)
	}
	if err = encoder.Encode(map[string]any{"type": "event_msg", "payload": map[string]string{
		"type": "user_message", "message": title,
	}}); err != nil {
		t.Fatal(err)
	}
}
