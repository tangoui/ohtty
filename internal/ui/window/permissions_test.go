package window

import (
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	permissionui "github.com/tangoui/ohtty/internal/ui/platform/permissions"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
)

func TestPermissionRows(t *testing.T) {
	snapshot := permissions.Snapshot{
		HelperPath: "/fixture/ohtty.app/Contents/Helpers/ohtty.app",
		Automation: []permissions.AutomationTarget{{Name: "Terminal", Status: permissions.Unknown}},
	}
	rows := permissionRows(snapshot, true)
	var names []string
	for _, row := range rows {
		names = append(names, row.name)
	}
	want := []string{"通知", "完全磁盘访问", "本地网络", "自动化 · Terminal", "登录项和后台运行", "钥匙串"}
	if !slices.Equal(names, want) {
		t.Fatalf("rows %v, want %v", names, want)
	}
	if !strings.Contains(rows[1].use, "通过探测判断") || !strings.Contains(rows[1].steps, snapshot.HelperPath) ||
		!strings.Contains(rows[1].steps, "重启后台服务") {
		t.Fatalf("incorrect Full Disk Access guidance: %+v", rows[1])
	}
	if !strings.Contains(rows[2].use, "首次连接局域网主机时系统会询问") || rows[2].status != permissions.Unknown {
		t.Fatalf("incorrect Local Network guidance: %+v", rows[2])
	}
	if len(permissionRows(snapshot, false)) != len(rows)-1 || rows[len(rows)-1].panel != "" {
		t.Fatal("version gating or Keychain guidance is incorrect")
	}
}

func TestPermissionStatusLabels(t *testing.T) {
	for _, tt := range []struct {
		panel       permissionui.Panel
		status      permissions.Status
		label, tone string
	}{
		{permissionui.Notifications, permissions.Undetermined, "未决定", "neutral"},
		{permissionui.Notifications, permissions.Denied, "已拒绝", "error"},
		{permissionui.Notifications, permissions.Allowed, "已允许", "success"},
		{permissionui.Notifications, permissions.Limited, "有限允许", "warning"},
		{permissionui.FullDisk, permissions.Denied, "未允许", "warning"},
		{permissionui.LocalNetwork, permissions.Unknown, "未知", "neutral"},
		{permissionui.LoginItems, permissions.Allowed, "已注册", "success"},
		{permissionui.LoginItems, permissions.Denied, "未注册", "warning"},
	} {
		if label, tone := permissionStatusLabel(permissionRow{panel: tt.panel, status: tt.status}); label != tt.label || tone != tt.tone {
			t.Errorf("%s %q got %q/%q, want %q/%q", tt.panel, tt.status, label, tone, tt.label, tt.tone)
		}
	}
}

func TestPermissionSettingsExpandedRowsKeepHeaderColumns(t *testing.T) {
	snapshot := permissions.Snapshot{
		Notification: permissions.Undetermined,
		Automation:   []permissions.AutomationTarget{{Name: "Terminal"}},
	}
	w := Window{settingsSection: permissionsSection, permissions: permissionsView{status: &snapshot}}
	rows := permissionRows(snapshot, permissionui.HasLocalNetworkPanel())
	d := ui.NewDriver(w.settingsWorkspace, ui.DriverOptions{Width: 900, Height: 1000, Accessibility: true})
	d.Settle()

	button := func(name string) geom.Rect {
		t.Helper()
		node, ok := d.A11yFind(a11y.RoleButton, name)
		if !ok {
			t.Fatalf("missing button %q", name)
		}
		return geom.Rect(node.Bounds)
	}
	textBounds := func(label string) geom.Rect {
		t.Helper()
		rect, ok := d.FindText(label)
		if !ok {
			t.Fatalf("missing text %q", label)
		}
		return rect
	}
	toggle := func(row permissionRow) string { return row.name + " · 详细步骤" }
	headerControls := []string{"请求通知权限", "前往通用"}
	for _, row := range rows {
		headerControls = append(headerControls, toggle(row))
		switch row.panel {
		case permissionui.FullDisk, permissionui.Automation, permissionui.LocalNetwork:
			headerControls = append(headerControls, row.name+" · 打开系统设置")
		}
	}
	initial := make(map[string]geom.Rect)
	for _, name := range headerControls {
		initial[name] = button(name)
	}
	checkColumns := func() {
		t.Helper()
		for _, name := range headerControls {
			if got := button(name).X; got != initial[name].X {
				t.Errorf("%q x = %v, collapsed x = %v", name, got, initial[name].X)
			}
		}
	}
	for i, row := range rows {
		d.Click(button(toggle(row)).Center())
		checkColumns()
		detail := textBounds(row.steps)
		if title := textBounds(row.name); detail.X != title.X {
			t.Errorf("%q detail x = %v, title x = %v", row.name, detail.X, title.X)
		}
		if gap := detail.Y - textBounds(row.use).Bottom(); gap < 8 || gap > 12 {
			t.Errorf("%q space above details = %v, want 8–12", row.name, gap)
		}
		if i+1 < len(rows) {
			next := rows[i+1]
			bottom := detail.Bottom()
			switch row.panel {
			case permissionui.Notifications, permissionui.LoginItems:
				bottom = button(row.name + " · 打开系统设置").Bottom()
			case permissionui.FullDisk:
				bottom = button("重启后台服务").Bottom()
			}
			if gap := textBounds(next.name).Y - bottom; gap < 20 {
				t.Errorf("%q details end %v points before %q, want room for both rows' padding", row.name, gap, next.name)
			}
		}
	}
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		d.Click(button(toggle(row)).Center())
		checkColumns()
		if _, ok := d.FindText(row.steps); ok {
			t.Errorf("%q details still present after collapse", row.name)
		}
	}
	for _, name := range headerControls {
		if got := button(name); got != initial[name] {
			t.Errorf("%q bounds after collapse = %v, initially %v", name, got, initial[name])
		}
	}
}
