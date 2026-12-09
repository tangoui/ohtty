package window

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

func TestSidebarDisplaysDistinctHomeSessionTitles(t *testing.T) {
	home := t.TempDir()
	w := Window{home: home}
	w.state.Groups = []model.Group{{ID: "home", Name: "~", Auto: true}}
	w.state.Sessions = []model.Session{
		{ID: "first", GroupID: "home", Dir: home, Name: "~", NameMode: "auto"},
		{ID: "second", GroupID: "home", Dir: home, Name: "~ 2", NameMode: "auto"},
	}
	d := ui.NewDriver(func(c *ui.Context) {
		w.prepareSessionTitles()
		w.sidebar(c)
	}, ui.DriverOptions{Width: 250, Height: 510, Accessibility: true})
	d.Settle()
	for _, text := range []string{"主目录", "主目录 · Shell", "主目录 · Shell · #2"} {
		if _, ok := d.FindText(text); !ok {
			t.Errorf("sidebar did not paint %q", text)
		}
	}
	for _, size := range []float32{28, 32} {
		tile := geom.R(10, 10, size, size)
		badge := avatarBadge(tile)
		if badge.W != 8 || badge.H != 8 || badge.Y-tile.Y < 3 || tile.Right()-badge.Right() < 3 {
			t.Errorf("status badge too close to %d-point tile edge: %v", int(size), badge)
		}
	}
}

func TestTabOverflowScrollsToLastTab(t *testing.T) {
	var w Window
	s := model.Session{ID: "session"}
	for i := 1; i <= 40; i++ {
		name := fmt.Sprintf("标签 %02d", i)
		s.Tabs = append(s.Tabs, model.Tab{ID: name, Name: name})
		w.tabs.ids = append(w.tabs.ids, name)
	}
	w.state.Sessions = []model.Session{s}
	w.view.session = s.ID
	d := ui.NewDriver(func(c *ui.Context) {
		ui.Row(c, func() { w.tabOverflow(c) }, layout.H(workspaceTitleHeight), layout.Middle())
	}, ui.DriverOptions{Width: 900, Height: 510, Accessibility: true})
	d.Settle()
	d.Key(input.KeyTab, 0)
	d.Key(input.KeyDown, 0)
	for range 39 {
		d.Key(input.KeyDown, 0)
	}
	last, ok := d.Find("标签 40")
	if !ok || last.Bottom() > 510 || last.H < 10 {
		t.Fatalf("last tab is outside the popup viewport: %v", last)
	}
	d.Scroll(last.Center(), -2500)
	first, ok := d.Find("标签 01")
	if !ok || first.Bottom() > 510 || first.H < 10 {
		t.Fatalf("first tab is outside the popup viewport after wheel scroll: %v", first)
	}
}

func TestSmallSettingsWindowCanReachTheLastSessionMuteSwitch(t *testing.T) {
	w := Window{settingsSection: alertsSection}
	for i := 1; i <= 16; i++ {
		name := fmt.Sprintf("会话 %02d", i)
		w.state.Sessions = append(w.state.Sessions, model.Session{ID: name, Name: name})
	}
	d := ui.NewDriver(w.settingsWorkspace, ui.DriverOptions{Width: 900, Height: 510, Accessibility: true})
	d.Settle()
	search, ok := d.A11yFind(a11y.RoleTextbox, "搜索设置")
	if !ok || search.Bounds.X+search.Bounds.W > 255 {
		t.Fatalf("settings navigation is too wide: %+v", search)
	}
	if _, ok := d.A11yFind(a11y.RoleButton, "保存"); ok {
		t.Fatal("settings still have a manual save button")
	}
	d.Scroll(geom.Pt(720, 380), 2500)
	last, ok := d.A11yFind(a11y.RoleSwitch, "静音 · 会话 16")
	if !ok || last.States.Has(a11y.Offscreen) || last.Bounds.Y+last.Bounds.H > 510 {
		t.Fatalf("last session mute switch is not reachable: %+v", last)
	}
	d.Click(geom.Pt(last.Bounds.X+last.Bounds.W/2, last.Bounds.Y+last.Bounds.H/2))
	if !w.notificationSettings.MutedSessions["会话 16"] {
		t.Fatal("clicking the last mute switch did not apply the setting")
	}
}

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

func TestAttentionUsesDistinctStatusIcons(t *testing.T) {
	for _, item := range []struct {
		pane     model.Pane
		activity activityState
		icon     string
	}{
		{model.Pane{}, activityAnswer, "lucide:circle-question-mark"},
		{model.Pane{}, activityApproval, "lucide:shield-exclamation-point"},
		{model.Pane{}, activityDone, "lucide:check"},
		{model.Pane{Status: model.Exited, ExitCode: 1}, 0, "lucide:x"},
		{model.Pane{}, activityInferred, "lucide:circle-dashed"},
		{model.Pane{Status: model.Running}, 0, "lucide:loader-circle"},
		{model.Pane{}, activityIdle, "lucide:circle"},
	} {
		if got := paneAppearance(item.pane, item.activity).glyph().Name; got != item.icon {
			t.Errorf("status glyph = %q, want %q", got, item.icon)
		}
	}
}

func TestAttentionPreview(t *testing.T) {
	w := &Window{home: "/Users/demo", connection: connectionRunning, client: &client.Client{}}
	w.branches = map[string]string{"work": "main"}
	w.view = selection{session: "work", pane: "agent"}
	w.activities = map[string]activityState{"agent": activityAnswer, "remote-agent": activityApproval}
	w.state.Sessions = []model.Session{
		{ID: "work", Name: "登录页改版", Dir: "/Users/demo/projects/ohtty", Root: &model.Node{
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
	if _, ok := d.A11yFind(a11y.RoleButton, "需要处理 · 2"); !ok {
		t.Fatal("the notification center does not count the waiting sessions")
	}
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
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

func TestSidebarNamesDuplicateTabsAndIndentsEachLevel(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project")
	pane := func(id string) model.Pane {
		return model.Pane{ID: id, LastCommand: "zsh", CurrentDir: dir}
	}
	session := model.Session{ID: "session", Name: "Workspace", Dir: dir, Tabs: []model.Tab{
		{ID: "one", Panes: []model.Pane{pane("p1"), pane("p2")}, Root: &model.Node{
			First: &model.Node{PaneID: "p1"}, Second: &model.Node{PaneID: "p2"},
		}},
		{ID: "two", Panes: []model.Pane{pane("p3")}, Root: &model.Node{PaneID: "p3"}},
		{ID: "three", Name: "zsh · project 2", Panes: []model.Pane{pane("p4")}, Root: &model.Node{PaneID: "p4"}},
	}}
	w := Window{
		state:    model.State{Sessions: []model.Session{session}},
		expanded: map[string]bool{session.ID: true},
		view:     selection{session: session.ID, tab: "two", pane: "p3"},
	}
	d := ui.NewDriver(w.sidebar, ui.DriverOptions{Width: 250, Height: 460, Accessibility: true})
	d.Settle()
	row, ok := d.A11yFind(a11y.RoleButton, "Workspace")
	if !ok {
		t.Fatal("missing session row")
	}
	first, ok := d.A11yFind(a11y.RoleButton, "标签页 zsh")
	if !ok {
		t.Fatal("missing first tab")
	}
	for _, name := range []string{"标签页 zsh 2", "标签页 zsh · project 2"} {
		other, ok := d.A11yFind(a11y.RoleButton, name)
		if !ok || other.Bounds.X != first.Bounds.X {
			t.Errorf("tab %q did not share the first tab's indent", name)
		}
	}
	split, ok := d.A11yFind(a11y.RoleButton, "分屏 zsh · project 1")
	if !ok || split.Bounds.X != first.Bounds.X+16 || first.Bounds.X != row.Bounds.X+sidebarTreeIndent {
		t.Fatal("expected tabs indented under the session and splits under their tab")
	}
	name, hasName := d.FindText("Workspace")
	count, hasCount := d.FindText("3")
	if !hasName || !hasCount || name.X >= count.X {
		t.Fatalf("session title and tab count are out of order: %v, %v", name, count)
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
	if !strings.Contains(first.Description, "本机 · "+filepath.Join("~", "workspace", "build")+" · codex") || !strings.Contains(second.Description, "失败 · 退出 7") {
		t.Fatalf("metadata: %s / %s", first.Description, second.Description)
	}
	if _, ok := d.A11yFind(a11y.RoleButton, "提醒中心"); !ok {
		t.Fatal("the notification center shows a count with nothing to handle")
	}
	w.activities = map[string]activityState{"A": activityApproval}
	d.Settle()
	if _, ok := d.A11yFind(a11y.RoleButton, "需要处理 · 1"); !ok {
		t.Fatal("the notification center does not count the pending approval")
	}
	// The session stays in place and names what it waits for.
	pending, ok := d.A11yFind(a11y.RoleButton, "构建服务")
	if _, tagged := d.FindText("等审批"); !ok || !tagged || pending.Bounds.Y >= second.Bounds.Y {
		t.Fatalf("pending session moved or untagged: %+v, tag %v", pending, tagged)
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
	if got := readSidebarWidth(profile); got != 999 {
		t.Fatal(got)
	}
	if err := writeSidebarWidth(profile, 30); err != nil {
		t.Fatal(err)
	}
	if got := readSidebarWidth(profile); got != minSidebarWidth {
		t.Fatal(got)
	}
}

func TestPaneCaptionAndVisibleAttention(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project")
	s := model.Session{Dir: dir, Root: &model.Node{First: &model.Node{PaneID: "one"}, Second: &model.Node{PaneID: "two"}},
		Panes: []model.Pane{{ID: "one", LastCommand: "zsh"}, {ID: "two", LastCommand: "zsh", CurrentDir: dir}}}
	titles := paneTitles(s, s.Root)
	if titles["one"] != "zsh · project 1" || titles["two"] != "zsh · project 2" {
		t.Fatalf("pane titles = %v", titles)
	}
	running := model.Pane{Status: model.Running}
	if paneAppearance(running, 0).visiblePaneBadge() || !paneAppearance(running, activityApproval).visiblePaneBadge() ||
		!paneAppearance(model.Pane{Status: model.Interrupted}, 0).visiblePaneBadge() {
		t.Fatal("incorrect pane badge visibility")
	}
}
func TestWorkspaceTypographyTokens(t *testing.T) {
	for _, dark := range []bool{false, true} {
		th := workspaceTheme(dark, nil)
		tuneWindowTheme(th)
		if th.FontSize != 14 || th.FontSizeSM != 12 || th.TextSecondary != th.TextTertiary {
			t.Errorf("dark=%v: got text sizes %v/%v and secondary color %v", dark, th.FontSize, th.FontSizeSM, th.TextSecondary)
		}
		if th.FontWeightStrong != 500 || th.Components.Button.FontWeight != 400 ||
			th.Components.Tag.FontWeight != 500 || th.Components.Tree.NodeSelectedFontWeight != 400 {
			t.Errorf("dark=%v: strong=%d button=%d badge=%d tree=%d", dark, th.FontWeightStrong, th.Components.Button.FontWeight, th.Components.Tag.FontWeight, th.Components.Tree.NodeSelectedFontWeight)
		}
		fg := th.Components.Terminal.Foreground
		want := theme.Hex("#3f3f46")
		if dark {
			want = theme.Hex("#d4d4d8")
		}
		terminal := th.Components.Terminal
		if fg != want || terminal.Cursor != fg || terminal.CursorText != terminal.Background {
			t.Errorf("dark=%v: terminal foreground %v and cursor %v, want %v", dark, fg, terminal.Cursor, want)
		}
	}
}
