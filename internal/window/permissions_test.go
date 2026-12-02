package window

import (
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/platform/permissions"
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
		panel       permissions.Panel
		status      permissions.Status
		label, tone string
	}{
		{permissions.Notifications, permissions.Undetermined, "未决定", "neutral"},
		{permissions.Notifications, permissions.Denied, "已拒绝", "error"},
		{permissions.Notifications, permissions.Allowed, "已允许", "success"},
		{permissions.Notifications, permissions.Limited, "有限允许", "warning"},
		{permissions.FullDisk, permissions.Denied, "未允许", "warning"},
		{permissions.LocalNetwork, permissions.Unknown, "未知", "neutral"},
		{permissions.LoginItems, permissions.Allowed, "已注册", "success"},
		{permissions.LoginItems, permissions.Denied, "未注册", "warning"},
	} {
		if label, tone := permissionStatusLabel(permissionRow{panel: tt.panel, status: tt.status}); label != tt.label || tone != tt.tone {
			t.Errorf("%s %q got %q/%q, want %q/%q", tt.panel, tt.status, label, tone, tt.label, tt.tone)
		}
	}
}
