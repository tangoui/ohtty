package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

func TestT41RemoteFilesViews(t *testing.T) {
	for _, mode := range []string{"light", "dark"} {
		t.Run(mode, func(t *testing.T) {
			th := theme.Shadcn()
			if mode == "dark" {
				th = theme.Shadcn(theme.Dark())
			}
			tuneWindowTheme(th)
			options := ui.DriverOptions{Width: 940, Height: 620, Theme: th, Accessibility: true}
			sshHost := model.SSHHost{ID: "ssh", Name: "开发主机", Host: "dev.example.test", User: "deploy", Port: 22, Auth: "agent"}
			ftpHost := model.SSHHost{ID: "ftp", Name: "文件主机", FileTransfer: &model.FileTransferConfig{
				Enabled: true, Protocol: model.FTP, Host: "files.example.test", User: "transfer", Port: 21,
			}}
			sshTab := model.Tab{ID: "terminal", Name: "开发主机", Kind: model.SSHTab, HostID: "ssh", Panes: []model.Pane{{ID: "pane", CurrentDir: "/srv/project", CurrentDirRemote: true}}}
			filesTab := model.Tab{ID: "files", Kind: model.SFTPTab, HostID: "ssh", Directory: "/srv/project"}
			session := model.Session{ID: "workspace", Name: "开发会话", Tabs: []model.Tab{sshTab, filesTab}, ActiveTab: filesTab.ID}
			var w Window
			w.state.SSHHosts = []model.SSHHost{sshHost, ftpHost}
			w.state.Sessions = []model.Session{session}
			w.view.session, w.view.tab = session.ID, filesTab.ID
			w.inspection.directory = filesTab.Directory
			w.inspection.remoteFiles = remoteFileView{
				directory: &ipc.Directory{Entries: []ipc.DirectoryEntry{
					{Name: []byte("docs"), Dir: true, Modified: 1762254000, Permissions: 0o755},
					{Name: []byte("README.md"), Size: 42, Modified: 1762254000, Permissions: 0o644},
					{Name: []byte("preview.png"), Size: 2048, Modified: 1762255000, Permissions: 0o644},
				}},
				path:   "README.md",
				viewer: fileInspection{document: workspaceDocument{preview: &ipc.FilePreview{Data: []byte("# 项目文件\n\n部署资料和配置示例。\n"), Size: 42}, markdown: true}},
				status: ipc.SFTPStatus{Ready: true, Polished: true, Permissions: true, LatencyMillis: 18},
			}
			for _, host := range []model.SSHHost{sshHost, ftpHost} {
				tab := w.state.Sessions[0].Tab(filesTab.ID)
				tab.HostID = host.ID
				w.inspection.remoteFiles.status.Permissions = host.ID == "ssh"
				files := ui.NewDriver(func(c *ui.Context) { ui.Column(c, func() { w.remoteFilesPage(c) }, layout.Fill()) }, options)
				files.Settle()
				if _, ok := files.A11yFind(a11y.RoleButton, "新建文件夹"); !ok {
					t.Fatal("missing new folder action")
				}
				_, warning := files.FindText(i18n.Text("remote.ftpWarning"))
				if warning != (host.ID == "ftp") {
					t.Fatalf("%s warning visibility = %v", host.ID, warning)
				}
				writeRemoteToolsEvidence(t, fileProtocolName(host.TransferConfig().Protocol)+"-"+mode, files)
			}

			w.beginSSHHost(ftpHost)
			w.sshForm.page = "fileTransfer"
			drawer := ui.NewDriver(w.sshHostDrawer, options)
			drawer.Settle()
			if _, ok := drawer.FindText(i18n.Text("remote.ftpWarning")); !ok {
				t.Fatal("FTP settings warning is missing")
			}
			writeRemoteToolsEvidence(t, "host-file-transfer-"+mode, drawer)

			w.client = &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.LocalHello().Capabilities}}
			w.state.Sessions[0].Tab(filesTab.ID).HostID = sshHost.ID
			w.view.tab = sshTab.ID
			w.tabs.active = sshTab.ID
			menu := ui.NewDriver(func(c *ui.Context) {
				ui.Column(c, func() {
					w.tabbar(c)
					w.remoteFilesPage(c)
				}, layout.Fill())
			}, options)
			menu.Settle()
			node, ok := menu.A11yFind(a11y.RoleButton, w.tabTitle(session, sshTab)+" · 终端形态菜单")
			if !ok {
				t.Fatal("missing terminal shape menu")
			}
			menu.Click(geom.Pt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2))
			menu.Settle()
			label := localizedRemoteFilesEntry().Label
			if _, ok := menu.FindText(label); !ok {
				t.Fatalf("missing %q in terminal menu", label)
			}
			writeRemoteToolsEvidence(t, "terminal-menu-"+mode, menu)
		})
	}
}
