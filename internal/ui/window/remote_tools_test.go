package window

import (
	"reflect"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

func TestSFTPFilesSortAndDownloadSelection(t *testing.T) {
	entries := []ipc.DirectoryEntry{{Name: []byte("small"), Size: 1}, {Name: []byte("large"), Size: 8}, {Name: []byte("docs"), Dir: true}, {Name: []byte(".secret"), Size: 100}}
	rows := sortedSFTPEntries(&ipc.Directory{Entries: entries}, false, "size", true)
	var paths []string
	for _, row := range rows {
		paths = append(paths, string(row.Name))
	}
	if !reflect.DeepEqual(paths, []string{"docs", "large", "small"}) {
		t.Fatalf("rows = %v", paths)
	}
	selected := sftpDownloadSelection(rows, map[string]bool{"docs": true, "large": true, "small": true})
	if !reflect.DeepEqual(selected, []string{"docs", "large", "small"}) {
		t.Fatalf("download selection = %v", selected)
	}
}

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
				directory: &ipc.Directory{Entries: []ipc.DirectoryEntry{
					{Name: []byte("docs"), Dir: true, Modified: 1762254000, Permissions: 0755},
					{Name: []byte("README.md"), Size: 31, Modified: 1762254000, Permissions: 0644},
					{Name: []byte("archive.tar"), Size: 18 << 20, Modified: 1762255000, Permissions: 0600},
				}},
				path:   "README.md",
				viewer: fileInspection{document: workspaceDocument{preview: &ipc.FilePreview{Data: []byte("# Build fixture\n\ngo test ./...\n"), Size: 30}, markdown: true}},
				status: ipc.SFTPStatus{Ready: true, Polished: true, LatencyMillis: 34},
				transfer: []ipc.FileTransfer{
					{ID: "done", Path: "/home/demo/projects/README.md", Direction: "download", State: "complete", Bytes: 31, Total: 31},
					{ID: "active", Path: "/home/demo/projects/archive.tar", Direction: "upload", State: "running", Bytes: 6 << 20, Total: 18 << 20, StartedUnixMillis: time.Date(2026, 1, 1, 8, 59, 56, 0, time.UTC).UnixMilli()},
				},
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
			clickRow := func(name string, mods input.Modifiers) {
				t.Helper()
				node, ok := files.A11yFind(a11y.RoleButton, name)
				if !ok {
					t.Fatalf("missing %s", name)
				}
				point := geom.Pt(node.Bounds.X+15, node.Bounds.Y+node.Bounds.H/2)
				files.Inject(input.Pointer{Kind: input.Move, Pos: point, Mods: mods})
				files.Inject(input.Pointer{Kind: input.Press, Pos: point, Mods: mods})
				files.Inject(input.Pointer{Kind: input.Release, Pos: point, Mods: mods})
				files.Settle()
			}
			clickRow("README.md", 0)
			clickRow("archive.tar", input.ModShift)
			if _, ok := files.FindText("下载 2 项"); !ok {
				t.Fatal("multi-selection did not expose batch download")
			}
			node, ok := files.A11yFind(a11y.RoleButton, "docs")
			if !ok {
				t.Fatal("missing folder row")
			}
			files.DropFiles(geom.Pt(node.Bounds.X+18, node.Bounds.Y+node.Bounds.H/2), t.TempDir())
			if !w.inspection.remoteFiles.queueOpen {
				t.Fatal("folder drop did not invoke upload")
			}
			writeRemoteToolsEvidence(t, "sftp-transfers-"+name, files)
			forwards := ui.NewDriver(w.forwardPanel, options)
			forwards.Settle()
			if _, ok := forwards.FindText("SSH 端口转发"); !ok {
				t.Fatal("forwarding panel not visible")
			}
			writeRemoteToolsEvidence(t, "ssh-forwards-"+name, forwards)
		})
	}
}
