package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

func TestSFTPTableStatusStaysBelowHeader(t *testing.T) {
	for _, tc := range []struct {
		name, label string
		dir         *ipc.Directory
	}{
		{"loading", "正在读取远程目录…", nil},
		{"empty", "目录为空", &ipc.Directory{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &Window{}
			w.inspection.remoteFiles = remoteFileView{directory: tc.dir}
			d := ui.NewDriver(func(c *ui.Context) {
				ui.Column(c, func() { w.sftpTable(c, nil) }, layout.Fill())
			}, ui.DriverOptions{Width: 640, Height: 400, Accessibility: true})
			d.Settle()
			header, ok := d.FindText("名称")
			if !ok {
				t.Fatal("missing name header")
			}
			status, ok := d.FindText(tc.label)
			if !ok {
				t.Fatalf("missing %q", tc.label)
			}
			if status.Y < header.Bottom() {
				t.Fatalf("status %+v overlaps header %+v", status, header)
			}
			if status.Y < 400/3 {
				t.Fatalf("status %+v is not centred in the list area", status)
			}
		})
	}
}

func TestSFTPNotConnectedShowsCentredConnectPrompt(t *testing.T) {
	err := i18n.NewError("backend.sshTerminalRequired")
	if !sshTerminalRequired(i18n.ErrorVersions{Original: err.Error()}) {
		t.Fatal("daemon error not recognised")
	}
	w := &Window{}
	w.inspection.remoteFiles = remoteFileView{err: err.Error(), needsTerminal: true}
	d := ui.NewDriver(func(c *ui.Context) {
		ui.Column(c, func() { w.remoteFilesPage(c) }, layout.Fill())
	}, ui.DriverOptions{Width: 900, Height: 600, Accessibility: true})
	d.Settle()
	if _, ok := d.FindText(err.Error()); ok {
		t.Fatal("raw daemon error should be replaced by the connect prompt")
	}
	if _, ok := d.FindText("名称"); ok {
		t.Fatal("file table should be hidden while not connected")
	}
	button, ok := d.FindText("打开 SSH 终端")
	if !ok {
		t.Fatal("missing open SSH terminal button")
	}
	if button.Y < 600/3 || button.Y > 600*3/4 {
		t.Fatalf("button %+v is not centred", button)
	}
}

func TestSFTPQueueEmptyIsCentred(t *testing.T) {
	w := &Window{}
	w.inspection.remoteFiles = remoteFileView{queueOpen: true}
	d := ui.NewDriver(func(c *ui.Context) {
		ui.Column(c, func() { w.sftpQueue(c) }, layout.Fill())
	}, ui.DriverOptions{Width: 800, Height: 220, Accessibility: true})
	d.Settle()
	label, ok := d.FindText("暂无传输")
	if !ok {
		t.Fatal("missing empty queue label")
	}
	if label.X < 800/3 || label.Y < 220/3 {
		t.Fatalf("empty queue label %+v is not centred", label)
	}
}
