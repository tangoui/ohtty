package window

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/layout"
)

func TestFileRootCrumbs(t *testing.T) {
	if got := fileRootCrumbs("a/b"); !slices.Equal(got, []fileRootCrumb{{"a", "a"}, {"b", "a/b"}}) {
		t.Fatalf("downward crumbs: %+v", got)
	}
	for _, invalid := range []string{"", ".", "../outside", "a/../b", "/root"} {
		if got := fileRootCrumbs(invalid); len(got) != 0 {
			t.Fatalf("%q should not be clickable: %+v", invalid, got)
		}
	}
}

func TestFileWorkbenchToolbarLayout(t *testing.T) {
	var w Window
	w.client = &client.Client{Welcome: ipc.Welcome{
		Capabilities: ipc.GitV1 | ipc.FilesWorkbenchV1 | ipc.WorkspaceSearchV1 | ipc.FileActionsV1 | ipc.TypedTabsV1,
	}}
	root := t.TempDir()
	session := &model.Session{Dir: root}
	f := &w.inspection.files
	f.root.Path = filepath.Join(root, strings.Repeat("long-root-segment-", 7))
	f.git.index.repository = true

	build := func(c *ui.Context) {
		ui.Column(c, func() { w.fileWorkbenchToolbar(c, session) }, layout.Fill())
	}
	find := func(d *ui.Driver, role a11y.Role, name string) a11y.Rect {
		t.Helper()
		node, ok := d.A11yFind(role, name)
		if !ok {
			t.Fatalf("missing %q", name)
		}
		return node.Bounds
	}
	for _, width := range []int{1440, 1100, 844, 495} {
		d := ui.NewDriver(build, ui.DriverOptions{Width: float32(width), Height: 200, Accessibility: true})
		d.Settle()
		last := find(d, a11y.RoleButton, "会话目录")
		filter := find(d, a11y.RoleTextbox, "按文件名筛选")
		// Tango's textbox excludes the search glyph and input padding.
		if filter.W < 87 || filter.W > 189 || width >= 1100 && filter.W < 187 || width == 495 && filter.W >= 187 {
			t.Fatalf("width %d filter bounds %+v", width, filter)
		}
		for _, next := range []a11y.Rect{filter, find(d, a11y.RoleButton, "仅改动"),
			find(d, a11y.RoleButton, "视图"), find(d, a11y.RoleButton, "快速打开文件"),
			find(d, a11y.RoleButton, "全文搜索"), find(d, a11y.RoleButton, "刷新文件")} {
			midDelta := last.Y + last.H/2 - next.Y - next.H/2
			if last.X+last.W > next.X+1 || midDelta > 4 || midDelta < -4 || next.X+next.W > float32(width) {
				t.Fatalf("width %d adjacent bounds overlap or leave toolbar: %+v %+v", width, last, next)
			}
			last = next
		}
	}
	f.git.limited = true
	d := ui.NewDriver(build, ui.DriverOptions{Width: 1100, Height: 200, Accessibility: true})
	d.Settle()
	node, ok := d.A11yFind(a11y.RoleButton, "仅改动")
	if !ok || !node.States.Has(a11y.Disabled) {
		t.Fatal("limit must disable the chip")
	}
	if _, ok := d.FindText("改动太多，暂不显示改动标记"); !ok {
		t.Fatal("limit notice is missing")
	}
	f.git = fileGitState{}
	f.root.Path = root
	d.Frame()
	for _, label := range []string{"仅改动", "会话目录"} {
		if _, ok := d.A11yFind(a11y.RoleButton, label); ok {
			t.Fatalf("%q visible outside its scope", label)
		}
	}
}

func TestFileWorkbenchSessionRootAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a symlink may require elevated permissions")
	}
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	var w Window
	w.client = &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.TypedTabsV1}}
	w.inspection.files.root.Path, _ = filepath.EvalSymlinks(root)
	d := ui.NewDriver(func(c *ui.Context) {
		w.fileWorkbenchToolbar(c, &model.Session{Dir: alias})
	}, ui.DriverOptions{Width: 650, Height: 100, Accessibility: true})
	d.Settle()
	if _, ok := d.A11yFind(a11y.RoleButton, "会话目录"); ok {
		t.Fatal("an alias of the same directory should not show a reset button")
	}
}

func TestFileChangesChipSelectedIncludesCheck(t *testing.T) {
	var w Window
	w.inspection.files.git.index.repository = true
	d := ui.NewDriver(func(c *ui.Context) {
		ui.Row(c, func() { w.fileChangesChip(c) }, layout.Fill())
	}, ui.DriverOptions{Width: 200, Height: 40, Accessibility: true})
	d.Settle()
	off, ok := d.A11yFind(a11y.RoleButton, "仅改动")
	if !ok || off.States.Has(a11y.Selected) {
		t.Fatal("expected an unchecked changes chip")
	}
	if err := d.A11yPerform(a11y.RoleButton, "仅改动", a11y.Press, ""); err != nil {
		t.Fatal(err)
	}
	d.Settle()
	on, ok := d.A11yFind(a11y.RoleButton, "仅改动")
	if !ok || !on.States.Has(a11y.Selected) || on.Bounds.W < off.Bounds.W+10 {
		t.Fatalf("expected room for the check icon in the selected chip, inactive=%+v active=%+v", off.Bounds, on.Bounds)
	}
}

func TestFileWorkbenchNavigationKeepsDraftOnCancel(t *testing.T) {
	for _, action := range []func(*Window){
		func(w *Window) { w.fileContextAction("pin", "child", nil) },
		func(w *Window) { w.openInspectionTabIn(model.FilesTab, nil, true) },
	} {
		var w Window
		f := &w.inspection.files
		f.root.Path = t.TempDir()
		f.doc().name = "draft.go"
		f.doc().text = editor.NewState("draft", f.doc().name, nil)
		t.Cleanup(f.doc().text.Close)
		f.doc().savedVersion = f.doc().text.Model.Buffer().AltVersion() + 1
		root, state := f.root.Path, f.doc().text
		action(&w)
		if !f.doc().leaveOpen || len(w.inspection.requests) != 0 {
			t.Fatal("root navigation bypassed leave confirmation")
		}
		f.doc().leaveOpen = false
		d := ui.NewDriver(w.workspaceLeaveDialog, ui.DriverOptions{Width: 500, Height: 300})
		d.Frame()
		if f.doc().leave != nil || f.root.Path != root || f.doc().text != state || !f.editorDirty() {
			t.Fatal("cancelling changed the draft or root")
		}
	}
}
