package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

func TestSSHDrawerFooterWrapsActions(t *testing.T) {
	for _, size := range []struct {
		name  string
		width float32
		wrap  bool
	}{
		{"regular", 800, false},
		{"narrow", 240, true},
	} {
		t.Run(size.name, func(t *testing.T) {
			var w Window
			w.beginSSHHost(model.SSHHost{ID: "host", Name: "Host", Host: "localhost", Port: 22, User: "dev", Auth: "agent"})
			driver := ui.NewDriver(w.sshHostDrawer, ui.DriverOptions{Width: size.width, Height: 560, Accessibility: true,
				Theme: configuredWorkspaceTheme(false, terminalAppearance{})})
			driver.Settle()
			find := func(name string) a11y.Rect {
				t.Helper()
				node, ok := driver.A11yFind(a11y.RoleButton, name)
				if !ok || node.Bounds.X < 0 || node.Bounds.X+node.Bounds.W > size.width || node.Bounds.Y+node.Bounds.H > 560 {
					t.Fatalf("%q is outside the drawer: %+v", name, node.Bounds)
				}
				return node.Bounds
			}
			test, connect, cancel, save := find("测试连接"), find("连接"), find("取消"), find("保存")
			if test.H != connect.H || test.H != cancel.H || test.H != save.H ||
				test.Y != connect.Y || cancel.Y != save.Y || (test.Y < cancel.Y) != size.wrap {
				t.Fatalf("misaligned footer actions: test=%+v connect=%+v cancel=%+v save=%+v", test, connect, cancel, save)
			}
		})
	}
}
