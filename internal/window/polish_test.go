package window

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tangoui/ohssh/internal/client"
	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/theme"
)

func TestStatusAppearance(t *testing.T) {
	cases := []struct {
		pane       model.Pane
		activity   activityState
		label, tag string
		shape      markerShape
	}{
		{pane: model.Pane{Status: model.Running, Command: model.Command{Kind: model.Codex}}, label: "运行中", tag: "processing", shape: markerDot},
		{pane: model.Pane{Status: model.Running, Command: model.Command{Kind: model.Shell}}, activity: activityIdle, label: "空闲", shape: markerDot},
		{pane: model.Pane{Status: model.Interrupted}, label: "已中断", shape: markerRing},
		{pane: model.Pane{Status: model.Exited, ExitCode: 7}, label: "失败 · 退出 7", tag: "error", shape: markerSquare},
		{activity: activityApproval, label: "等审批", tag: "error", shape: markerDot},
		{activity: activityAnswer, label: "等回答", tag: "warning", shape: markerDot},
		{activity: activityDone, label: "跑完", tag: "success", shape: markerDot},
		{activity: activityInferred, label: "可能在等审批", tag: "purple", shape: markerDot},
	}
	for _, tc := range cases {
		got := paneAppearance(tc.pane, tc.activity)
		if got.label != tc.label || got.tag != tc.tag || got.shape != tc.shape {
			t.Errorf("%q => %+v", tc.label, got)
		}
	}
}

func TestAttentionPreview(t *testing.T) {
	w := &Window{home: "/Users/demo", connection: "运行中", client: &client.Client{}}
	w.branch = "main"
	w.view = selection{session: "work", pane: "agent"}
	w.activities = map[string]activityState{"agent": activityAnswer, "remote-agent": activityApproval}
	w.state.Sessions = []model.Session{
		{ID: "work", Name: "登录页改版", Dir: "/Users/demo/projects/ohssh", Root: &model.Node{
			ID: "across", Direction: model.Across, Ratio: .53, First: &model.Node{PaneID: "agent"}, Second: &model.Node{
				ID: "down", Direction: model.Down, Ratio: .5, First: &model.Node{PaneID: "preview"}, Second: &model.Node{PaneID: "build"},
			},
		}, Panes: []model.Pane{
			{ID: "agent", Status: model.Running, LastCommand: "claude"},
			{ID: "preview", Status: model.Running, LastCommand: "pnpm dev"},
			{ID: "build", Status: model.Exited, ExitCode: 1, LastCommand: "go test ./..."},
		}},
		{ID: "pending", Name: "API 重构", Dir: "/Users/demo/projects/services/api", Panes: []model.Pane{{ID: "remote-agent", Status: model.Running, LastCommand: "codex"}}},
		{ID: "failed", Name: "数据库迁移测试", Dir: "/Users/demo/projects/services/production/migration/database", Panes: []model.Pane{{ID: "migrate", Status: model.Exited, ExitCode: 7, LastCommand: "go test ./..."}}},
	}
	d := ui.NewDriver(w.page, ui.DriverOptions{Width: 1140, Height: 720, Theme: theme.AntDesign(theme.Dark()), Accessibility: true})
	d.Settle()
	if _, ok := d.FindText("需要处理 · 2"); !ok {
		t.Fatal("missing attention group")
	}
	if evidence := os.Getenv("OHSSH_EVIDENCE"); evidence != "" {
		f, err := os.Create(filepath.Join(evidence, "polish-attention.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, d.Frame()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSessionRowsShowMetadataAndSelectedState(t *testing.T) {
	home := t.TempDir()
	w := &Window{home: home, view: selection{session: "second"}}
	w.state.Sessions = []model.Session{
		{ID: "first", Name: "构建服务", Dir: filepath.Join(home, "workspace", "build"), Panes: []model.Pane{{ID: "A", Status: model.Running, Command: model.Command{Kind: model.Codex}, LastCommand: "codex"}}},
		{ID: "second", Name: "迁移测试", Dir: filepath.Join(home, "db"), Panes: []model.Pane{{ID: "B", Status: model.Exited, ExitCode: 7, LastCommand: "go test"}}},
	}
	d := ui.NewDriver(w.sidebar, ui.DriverOptions{Width: 250, Height: 460, Accessibility: true})
	d.Settle()
	first, ok := d.A11yFind(a11y.RoleButton, "构建服务")
	if !ok {
		t.Fatal("missing first session")
	}
	second, ok := d.A11yFind(a11y.RoleButton, "迁移测试")
	if !ok || second.Bounds.Y <= first.Bounds.Y || first.States.Has(a11y.Selected) || !second.States.Has(a11y.Selected) {
		t.Fatalf("rows: %+v / %+v", first, second)
	}
	if !strings.Contains(first.Description, "本机 · ~/workspace/build · codex") || !strings.Contains(second.Description, "失败 · 退出 7") {
		t.Fatalf("metadata: %s / %s", first.Description, second.Description)
	}
	if _, ok := d.FindText("需要处理"); ok {
		t.Fatal("empty attention group visible")
	}
	w.activities = map[string]activityState{"A": activityApproval}
	d.Settle()
	pending, ok := d.FindText("需要处理 · 1")
	if !ok || pending.Y >= first.Bounds.Y {
		t.Fatalf("attention group not above host: %+v", pending)
	}
}

func TestWindowSettingsPersistAndClamp(t *testing.T) {
	profile := ipc.Profile{Root: filepath.Join(t.TempDir(), "profile")}
	if got := readSidebarWidth(profile); got != 250 {
		t.Fatal(got)
	}
	if err := writeSidebarWidth(profile, 315); err != nil {
		t.Fatal(err)
	}
	if got := readSidebarWidth(profile); got != 315 {
		t.Fatal(got)
	}
	if err := writeSidebarWidth(profile, 999); err != nil {
		t.Fatal(err)
	}
	if got := readSidebarWidth(profile); got != 360 {
		t.Fatal(got)
	}
}

func TestGitBranchReadsWorktreeHead(t *testing.T) {
	root := t.TempDir()
	worktree := filepath.Join(root, "checkout")
	gitDir := filepath.Join(root, "meta")
	for _, dir := range []string{worktree, gitDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: ../meta\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/topic/ui\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readBranch(worktree); got != "topic/ui" {
		t.Fatal(got)
	}
}
