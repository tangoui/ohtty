package window

import (
	"testing"

	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/layout"
)

// A settings row without help text centers its lone title.
func TestSettingsRowCentersALoneTitle(t *testing.T) {
	driver := ui.NewDriver(func(c *ui.Context) {
		ui.Column(c, func() {
			settingsRow(c, "Language", "", func() { ui.Button(c, "Chinese").Clicked() })
		}).Semantics(a11y.RoleGroup, "row")
	}, ui.DriverOptions{Width: 400, Height: 120, Accessibility: true, Theme: configuredWorkspaceTheme(false, terminalAppearance{})})
	driver.Settle()
	row, _ := driver.A11yFind(a11y.RoleGroup, "row")
	title, ok := driver.A11yFind(a11y.RoleText, "Language")
	if row == nil || !ok {
		t.Fatal("missing row or title")
	}
	if d := (title.Bounds.Y + title.Bounds.H/2) - (row.Bounds.Y + row.Bounds.H/2); d < -1 || d > 1 {
		t.Fatalf("title %+v is off the middle of row %+v", title.Bounds, row.Bounds)
	}
}

// A tool row's capability tags and action button are chips of one size.
func TestAgentToolChipsShareOneSize(t *testing.T) {
	driver := ui.NewDriver(func(c *ui.Context) {
		chips := newAgentToolChips(c, "终端", "聊天", "文档", "安装", "更新", "停止")
		ui.Row(c, func() {
			ui.Row(c, func() { chips.tag(c, "终端") }).Semantics(a11y.RoleGroup, "terminal")
			ui.Row(c, func() { chips.tag(c, "聊天") }).Semantics(a11y.RoleGroup, "chat")
			chips.buttons(c, func() { ui.Button(c, "文档").Small().Layout(layout.MinW(chips.width)).Clicked() })
		}, layout.Middle(), layout.Gap(4))
	}, ui.DriverOptions{Width: 400, Height: 80, Accessibility: true, Theme: configuredWorkspaceTheme(false, terminalAppearance{})})
	driver.Settle()
	var sizes []a11y.Rect
	for _, find := range []struct {
		role  a11y.Role
		label string
	}{{a11y.RoleGroup, "terminal"}, {a11y.RoleGroup, "chat"}, {a11y.RoleButton, "文档"}} {
		node, ok := driver.A11yFind(find.role, find.label)
		if !ok {
			t.Fatalf("missing %q", find.label)
		}
		sizes = append(sizes, node.Bounds)
	}
	for _, size := range sizes[1:] {
		if size.W != sizes[0].W || size.H != sizes[0].H || size.Y != sizes[0].Y {
			t.Fatalf("chips differ: %+v", sizes)
		}
	}
}
