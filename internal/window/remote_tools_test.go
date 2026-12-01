package window

import (
	"testing"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

func TestRemoteToolsViews(t *testing.T) {
	for _, name := range []string{"light", "dark"} {
		t.Run(name, func(t *testing.T) {
			th := theme.Shadcn()
			if name == "dark" {
				th = theme.Shadcn(theme.Dark())
			}
			tuneWindowTheme(th)
			options := ui.DriverOptions{Width: 960, Height: 500, Theme: th, Accessibility: true}
			var w Window
			w.inspection.directory = "/home/demo/projects"
			w.inspection.remoteFiles = remoteFileView{
				directory: &ipc.Directory{Entries: []ipc.DirectoryEntry{{Name: []byte("docs"), Dir: true}, {Name: []byte("README.md")}}},
				path:      "README.md",
				preview:   &ipc.FilePreview{Data: []byte("# Build fixture\n\ngo test ./...\n")},
				transfer:  []ipc.FileTransfer{{Path: "/home/demo/projects/README.md", Direction: "download", State: "complete", Bytes: 31, Total: 31}},
			}
			w.forward = forwardView{open: true, rule: model.SSHForward{Kind: "L"}, rules: []model.SSHForward{
				{Kind: "L", BindHost: "127.0.0.1", BindPort: 8080, TargetHost: "127.0.0.1", TargetPort: 3000, Saved: true},
				{Kind: "D", BindHost: "127.0.0.1", BindPort: 1080, Paused: true},
			}}
			files := ui.NewDriver(func(c *ui.Context) {
				ui.Column(c, func() { w.remoteFilesPage(c) }, layout.Fill())
			}, options)
			files.Settle()
			if _, ok := files.FindText("传输队列"); !ok {
				t.Fatal("SFTP transfer queue not visible")
			}
			writeRemoteToolsEvidence(t, "sftp-"+name, files)
			forwards := ui.NewDriver(w.forwardPanel, options)
			forwards.Settle()
			if _, ok := forwards.FindText("SSH 端口转发"); !ok {
				t.Fatal("forwarding panel not visible")
			}
			writeRemoteToolsEvidence(t, "ssh-forwards-"+name, forwards)
		})
	}
}
