package window

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/ssh/auth"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

func TestHostSettingsCardsAndDrawer(t *testing.T) {
	for _, skin := range []string{"light", "dark"} {
		t.Run(skin, func(t *testing.T) {
			th := theme.Shadcn()
			if skin == "dark" {
				th = theme.Shadcn(theme.Dark())
			}
			tuneWindowTheme(th)
			w := &Window{settingsOpen: true, settingsSection: hostsSection, client: &client.Client{}}
			w.client.Welcome.Capabilities = ipc.TerminalSSHV1
			w.state.SSHHosts = []model.SSHHost{
				{ID: "prod", Name: "prod-01", Host: "192.0.2.21", User: "deploy", Port: 65535, Auth: "agent", JumpID: "bastion", DefaultDir: "/srv/app"},
				{ID: "ml", Name: "gpu-box", Host: "gpu.example.org", User: "ml", Port: 2222, Auth: "key"},
				{ID: "bastion", Name: "bastion", Host: "192.0.2.40", User: "ops", Port: 22, Auth: "agent"},
			}
			w.state.Sessions = []model.Session{
				{ID: "deploy-1", Tabs: []model.Tab{{Kind: model.SSHTab, HostID: "prod", Panes: []model.Pane{{ID: "prod-1", Status: model.Running}, {ID: "prod-2", Status: model.Running}}}}},
				{ID: "deploy-2", Tabs: []model.Tab{{Kind: model.SSHTab, HostID: "prod", Panes: []model.Pane{{ID: "prod-3", Status: model.Running}}}}},
				{ID: "ml-1", Tabs: []model.Tab{{Kind: model.SSHTab, HostID: "ml", Panes: []model.Pane{{ID: "gpu-1", Status: model.Running}}}}},
			}
			w.sshSettings.stages = map[string]string{"prod-1": "ready", "prod-2": "ready", "prod-3": "ready", "gpu-1": "reconnecting"}
			d := ui.NewDriver(w.settingsWorkspace, ui.DriverOptions{Width: 1140, Height: 720, Theme: th, Accessibility: true})
			d.Settle()
			click := func(name string) {
				t.Helper()
				button, ok := d.A11yFind(a11y.RoleButton, name)
				if !ok {
					t.Fatalf("missing button %q", name)
				}
				d.Click(geom.Pt(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2))
			}
			if _, ok := d.FindText("deploy@192.0.2.21:65535 · 经 bastion · 2 个会话"); !ok {
				t.Fatal("incorrect host summary")
			}
			writeHostsEvidence(t, d, "hosts-"+skin)
			click("编辑 prod-01")
			if !w.sshForm.open || w.sshForm.host.ID != "prod" {
				t.Fatal("edit did not open the selected host")
			}
			probe, ok := d.A11yFind(a11y.RoleButton, "测试连接")
			if !ok {
				t.Fatal("connection test not in drawer footer")
			}
			palette, ok := d.A11yFind(a11y.RoleCombobox, "单独终端配色")
			if !ok {
				t.Fatal("host appearance was not rendered in the connection drawer")
			}
			click("主机颜色 · 蓝色")
			if w.sshForm.host.Color != "#2563eb" || w.state.SSHHosts[0].Color != "" {
				t.Fatal("color selection did not stay in the host draft")
			}
			connect, ok := d.A11yFind(a11y.RoleButton, "连接")
			if !ok || connect.Bounds.Y != probe.Bounds.Y || connect.Bounds.X <= probe.Bounds.X {
				t.Fatal("connect button does not share the footer with the connection test")
			}
			if danger, ok := d.FindText("危险操作"); !ok || danger.Y < palette.Bounds.Y+palette.Bounds.H {
				t.Fatal("danger group must follow the appearance controls")
			}
			digitsWidth := text.Width("65535", text.Style{Size: th.FontSize})
			if port, ok := d.A11yFind(a11y.RoleTextbox, "端口"); !ok || port.Value != "65535" || port.Bounds.W < digitsWidth+5 {
				t.Fatalf("port field does not have space for a five-digit port: %#v", port)
			}
			writeHostsEvidence(t, d, "host-editor-"+skin)
			click("删除主机")
			if !w.sshForm.confirmDelete || !w.sshForm.open || w.sshForm.busy || w.sshForm.message != "" {
				t.Fatal("delete must open a confirmation before submitting")
			}
			writeHostsEvidence(t, d, "host-delete-confirm-"+skin)
			click("取消删除")
			if w.sshForm.confirmDelete || !w.sshForm.open || w.sshForm.host.ID != "prod" {
				t.Fatal("cancelling deletion must keep the current draft open")
			}
			click("删除主机")
			click("确认删除")
			if w.sshForm.confirmDelete || !w.sshForm.failed || w.sshForm.message != "后台服务未连接" {
				t.Fatal("confirmed deletion did not reach the request path")
			}
			click("取消")
			click("设置 已知主机")
			if w.settingsSection != knownHostsSection {
				t.Fatal("known hosts did not open from navigation")
			}
			if _, ok := d.FindText("首次连接并确认指纹后会出现在这里"); !ok {
				t.Fatal("known hosts empty state not rendered")
			}
			writeHostsEvidence(t, d, "known-empty-"+skin)
			at := time.Date(2026, 11, 30, 14, 25, 0, 0, time.UTC)
			w.sshSettings.known = []auth.KnownHostEntry{
				{ID: "a", Hosts: []string{"[gpu.example.org]:2222"}, Algorithm: "ssh-ed25519", Fingerprint: "SHA256:very-long-fingerprint-demo1234", TrustedAt: &at},
				{ID: "b", Hosts: []string{"192.0.2.21"}, Algorithm: "ecdsa-sha2-nistp256", Fingerprint: "SHA256:another-demo-key9876"},
			}
			d.Settle()
			if _, ok := d.FindText("首次信任时间"); !ok {
				t.Fatal("missing known-host table headings")
			}
			writeHostsEvidence(t, d, "known-hosts-"+skin)
			click("设置 主机")
			w.state.SSHHosts = nil
			d.Settle()
			click("添加主机")
			if w.sshForm.host.Port != 22 || w.sshForm.page != "connection" {
				t.Fatal("new host did not initialize default connection fields")
			}
		})
	}
}

func TestProductionHostColorAndBorder(t *testing.T) {
	for _, dark := range []bool{false, true} {
		appearance := "light"
		if dark {
			appearance = "dark"
		}
		t.Run(appearance, func(t *testing.T) {
			pane := model.Pane{ID: "remote-pane", Status: model.Running}
			session := model.Session{ID: "remote", Name: "发布检查", ActiveTab: "remote-tab",
				Tabs: []model.Tab{{ID: "remote-tab", Kind: model.SSHTab, HostID: "prod", Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}}}}
			w := Window{state: model.State{Sessions: []model.Session{session},
				SSHHosts: []model.SSHHost{{ID: "prod", Name: "prod-01", Color: "#2563eb", Production: true, TerminalScheme: "nord"}}}}
			w.showSession(session.ID)
			d := ui.NewDriver(w.page, ui.DriverOptions{Width: 1140, Height: 720, Theme: configuredWorkspaceTheme(dark, terminalAppearance{}), Accessibility: true})
			d.Settle()
			if _, ok := d.A11yFind(a11y.RoleButton, "主机 prod-01"); !ok {
				t.Fatal("sidebar host heading is missing")
			}
			if _, ok := d.FindText("生产"); !ok {
				t.Fatal("production indicator is missing")
			}
			pixels := d.Frame()
			writeHostsEvidence(t, d, "production-"+appearance)
			var red, blue int
			for y := range pixels.Bounds().Dy() {
				for x := range pixels.Bounds().Dx() {
					pixel := pixels.RGBAAt(x, y)
					if int(pixel.R)-int(pixel.G) >= 65 && int(pixel.R)-int(pixel.B) >= 65 {
						red++
					}
					if pixel.R == 0x25 && pixel.G == 0x63 && pixel.B == 0xeb {
						blue++
					}
				}
			}
			if red < 200 || blue < 15 {
				t.Fatalf("production border or remote tab/heading dots missing: red=%d blue=%d", red, blue)
			}
		})
	}
}

func writeHostsEvidence(t *testing.T, d *ui.Driver, name string) {
	t.Helper()
	if dir := os.Getenv("OHTTY_HOSTS_EVIDENCE"); dir != "" {
		file, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, d.Frame()); err != nil {
			t.Fatal(err)
		}
	}
}
