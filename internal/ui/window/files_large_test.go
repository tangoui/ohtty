package window

import (
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/layout"
)

func largeFileWindow(preview *ipc.FilePreview) *Window {
	w := &Window{client: &client.Client{Welcome: ipc.Welcome{
		Capabilities: ipc.FilesWorkbenchV1 | ipc.GitV1 | ipc.TypedTabsV1 | ipc.FileActionsV1 | ipc.FileDocumentV1,
	}}}
	w.view.tab = "file"
	f := &w.inspection.files
	f.root.Path = "/home/demo"
	f.doc().preview = preview
	f.doc().name = "tango.bundle"
	return w
}

func TestFileWorkspaceLargeBinaryNotice(t *testing.T) {
	w := largeFileWindow(&ipc.FilePreview{
		Size: 7072441, MIME: "text/plain; charset=utf-8", Binary: true, Truncated: true, ReadOnly: "size",
	})
	t.Cleanup(w.inspection.files.closePreview)
	d := ui.NewDriver(func(c *ui.Context) { ui.Column(c, func() { w.filePreview(c) }, layout.Fill()) },
		ui.DriverOptions{Width: 700, Height: 420, Accessibility: true})
	d.Settle()
	notice, ok := d.A11yFind(a11y.RoleText, "只读 · 文件大于 5 MiB")
	if !ok {
		t.Fatal("missing the read-only notice")
	}
	var label *a11y.Node
	for _, node := range d.A11yFindAll(a11y.RoleText, "") {
		if strings.Contains(node.Name, "二进制文件") && node != notice {
			label = node
		}
	}
	if label == nil {
		t.Fatal("binary content is not described as a binary file")
	}
	if strings.Contains(label.Name, "text/plain") {
		t.Fatalf("binary file is labelled with a text MIME type: %q", label.Name)
	}
	if notice.Bounds.Y+notice.Bounds.H > label.Bounds.Y {
		t.Fatalf("read-only notice %+v overlaps the content label %+v", notice.Bounds, label.Bounds)
	}
	if _, ok := d.A11yFind(a11y.RoleButton, "用默认应用打开"); !ok {
		t.Fatal("an unpreviewable file offers no way to open it")
	}
}

func TestFileWorkspaceTruncatedTextNotice(t *testing.T) {
	w := largeFileWindow(&ipc.FilePreview{
		Data: []byte("line one\nline two\n"), Size: 7072441, MIME: "text/plain; charset=utf-8", Truncated: true, ReadOnly: "size",
	})
	t.Cleanup(w.inspection.files.closePreview)
	d := ui.NewDriver(func(c *ui.Context) { ui.Column(c, func() { w.filePreview(c) }, layout.Fill()) },
		ui.DriverOptions{Width: 700, Height: 420, Accessibility: true})
	d.Settle()
	if _, ok := d.A11yFind(a11y.RoleText, "只读 · 文件大于 5 MiB，仅显示前 2 MiB"); !ok {
		t.Fatal("a truncated text preview does not say only the start is shown")
	}
}
