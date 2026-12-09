package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

func TestSSHDrawerLanguageSwitchKeepsPage(t *testing.T) {
	previous := i18n.Current()
	t.Cleanup(func() { i18n.SetCurrent(previous) })
	i18n.SetCurrent(i18n.Chinese)
	var w Window
	w.beginSSHHost(model.SSHHost{ID: "host", Name: "Host", Host: "localhost", Port: 22, User: "dev", Auth: "agent"})
	w.sshForm.page = "fileTransfer"
	draw := func() *ui.Driver {
		driver := ui.NewDriver(w.sshHostDrawer, ui.DriverOptions{Width: 800, Height: 560, Accessibility: true})
		driver.Settle()
		return driver
	}
	if _, ok := draw().A11yFind(a11y.RoleSwitch, "启用文件传输"); !ok {
		t.Fatal("file transfer page missing in Chinese")
	}
	i18n.SetCurrent(i18n.English)
	if _, ok := draw().A11yFind(a11y.RoleSwitch, "Enable File Transfer"); !ok {
		t.Fatal("file transfer page missing in English")
	}
	if w.sshForm.page != "fileTransfer" {
		t.Fatalf("page = %q after switching language", w.sshForm.page)
	}
}

func TestSSHDrawerFitsLocalizedConnectionSettings(t *testing.T) {
	previous := i18n.Current()
	t.Cleanup(func() { i18n.SetCurrent(previous) })
	for _, language := range []i18n.Language{i18n.Chinese, i18n.English} {
		t.Run(string(language), func(t *testing.T) {
			i18n.SetCurrent(language)
			for _, width := range []float32{1140, 300} {
				var w Window
				w.beginSSHHost(model.SSHHost{ID: "host", Name: "Host", Host: "localhost", Port: 22, User: "dev", Auth: "agent"})
				theme := configuredWorkspaceTheme(false, terminalAppearance{})
				driver := ui.NewDriver(w.sshHostDrawer, ui.DriverOptions{Width: width, Height: 720, Accessibility: true, Theme: theme})
				driver.Settle()
				hint, ok := driver.A11yFind(a11y.RoleText, i18n.Text("remote.hostIdentityHint"))
				// Whether the hint wraps at full width depends on the platform font;
				// the narrow drawer always has to wrap it.
				oneLine := theme.FontSizeSM * theme.LineHeight
				if !ok || hint.Bounds.X+hint.Bounds.W > width-16 || width == 300 && hint.Bounds.H <= oneLine {
					t.Errorf("width %.0f: hint should fit on multiple lines: %+v", width, hint)
				}
				for _, key := range []string{"connect", "authenticationTab", "network", "portForwarding", "fileTransfer"} {
					segment, shown := driver.A11yFind(a11y.RoleRadio, i18n.Text("remote."+key))
					if shown != (width == 1140) || shown && segment.Bounds.X+segment.Bounds.W > width-16 {
						t.Errorf("width %.0f: unexpected segment %s: %+v", width, key, segment)
					}
				}
				if width != 1140 {
					if _, ok := driver.A11yFind(a11y.RoleCombobox, i18n.Text("remote.hostSettingsCategory")); !ok {
						t.Error("missing category selector in narrow drawer")
					}
				}
			}
		})
	}
}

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
