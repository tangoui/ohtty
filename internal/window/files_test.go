package window

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
)

func TestSessionTitlesFollowFocusedDirectoryAndKeepManualNames(t *testing.T) {
	home := t.TempDir()
	sub := filepath.Join(home, "project")
	w := Window{home: home}
	w.state.Sessions = []model.Session{
		{ID: "a", Name: "~", NameMode: "auto", Dir: home, Panes: []model.Pane{{ID: "home", CurrentDir: home}, {ID: "work", CurrentDir: sub}}},
		{ID: "b", Name: "project", NameMode: "manual", Dir: home},
	}
	w.view.session, w.view.pane = "a", "home"
	w.prepareSessionTitles()
	if got := w.sessionTitle(w.state.Sessions[0]); got != "主目录 · Shell" {
		t.Fatalf("home title = %q", got)
	}
	w.view.pane = "work"
	w.prepareSessionTitles()
	if auto, manual := w.sessionTitle(w.state.Sessions[0]), w.sessionTitle(w.state.Sessions[1]); auto != "project · Shell" || manual != "project" {
		t.Fatalf("titles = %q and %q", auto, manual)
	}
}

func TestFileTreeFillsViewportAndScrollsToLastRow(t *testing.T) {
	var w Window
	files := &w.inspection.files
	root := &ipc.Directory{}
	for i := 1; i <= 120; i++ {
		root.Entries = append(root.Entries, ipc.DirectoryEntry{Name: []byte(fmt.Sprintf("file-%03d", i))})
	}
	files.directories = map[string]*ipc.Directory{".": root}
	files.tree = files.treeNodes(".")
	d := ui.NewDriver(func(c *ui.Context) { w.inspectionSplit(c, func() { w.fileTree(c) }, func() {}) },
		ui.DriverOptions{Width: 800, Height: 620, Accessibility: true})
	d.Settle()
	for range 3 {
		if d.NeedsFrame() {
			d.Frame()
		}
	}
	node, ok := d.A11yFind(a11y.RoleTree, "文件树")
	if !ok || node.Bounds.H < 560 {
		t.Fatalf("tree viewport = %+v, want at least 560 px", node)
	}
	rows := d.A11yFindAll(a11y.RoleTreeItem, "")
	if len(rows) < 15 || len(rows) >= 120 {
		t.Fatalf("initial rows = %d, want a virtual viewport", len(rows))
	}
	at := geom.Pt(node.Bounds.X+30, node.Bounds.Y+100)
	d.Scroll(at, 5000)
	final, ok := d.A11yFind(a11y.RoleTreeItem, "file-120")
	if !ok || final.States.Has(a11y.Offscreen) {
		t.Fatalf("last file unreachable: %+v", final)
	}
	d.Resize(800, 460)
	d.Frame()
	for range 3 {
		if d.NeedsFrame() {
			d.Frame()
		}
	}
	node, ok = d.A11yFind(a11y.RoleTree, "文件树")
	if !ok || node.Bounds.H < 400 || node.Bounds.H > 460 {
		t.Fatalf("resized tree viewport = %+v", node)
	}
}

func TestFileNameDisplayEscapesControlBytesLosslessly(t *testing.T) {
	for input, want := range map[string]string{
		"Icon\r": "Icon\\r", "Icon\\r": "Icon\\\\r", "a\nb": "a\\nb",
		string([]byte{'a', 0xff}): "a\\xff",
	} {
		if got := inspectLabel(input); got != want {
			t.Errorf("%q displayed as %q, want %q", input, got, want)
		}
	}
}

func TestEmptyFilePreviewShowsEmptyState(t *testing.T) {
	var w Window
	w.inspection.files.preview = &ipc.FilePreview{MIME: "text/plain"}
	d := ui.NewDriver(w.filePreview, ui.DriverOptions{Width: 460, Height: 390, Accessibility: true})
	d.Settle()
	if _, ok := d.A11yFind(a11y.RoleText, "空文件"); !ok {
		t.Fatal("empty text file did not render its empty state")
	}
	if _, ok := d.A11yFind(a11y.RoleTextbox, "文件预览"); ok {
		t.Fatal("empty text file has an editor")
	}
}
