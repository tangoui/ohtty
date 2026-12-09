package window

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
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
		if filter.W < 87 || filter.W > 171 || width >= 1100 && filter.W < 167 || width == 495 && filter.W >= 167 {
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

func newFileViewToolbarDriver(scale float32) *ui.Driver {
	var w Window
	w.client = &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.WorkspaceSearchV1}}
	w.inspection.files.root.Path = "ohtty"
	th := workspaceTheme(false, nil)
	tuneWindowTheme(th)
	return ui.NewDriver(func(c *ui.Context) {
		ui.Column(c, func() { w.fileWorkbenchToolbar(c, nil) }, layout.Fill())
	}, ui.DriverOptions{Width: 640, Height: 240, Scale: scale, Theme: th, Accessibility: true})
}

func fileViewToolbarButton(t *testing.T, d *ui.Driver, key string) *a11y.Node {
	t.Helper()
	label := i18n.Text(key)
	node, ok := d.A11yFind(a11y.RoleButton, label)
	if !ok {
		t.Fatalf("missing toolbar button %q", label)
	}
	return node
}

func TestFileViewButtonMatchesToolbar(t *testing.T) {
	const scale = 2
	d := newFileViewToolbarDriver(scale)
	frame := d.Settle()
	view := fileViewToolbarButton(t, d, "fileWorkspace.view").Bounds
	find := fileViewToolbarButton(t, d, "fileWorkspace.quickOpen").Bounds
	search := fileViewToolbarButton(t, d, "fileWorkspace.fullSearch").Bounds
	if view.H != 28 || math.Abs(float64(view.H-find.H)) > 1 {
		t.Errorf("view and adjacent icon button heights = %g and %g, want 28", view.H, find.H)
	}
	if delta := view.Y + view.H/2 - find.Y - find.H/2; math.Abs(float64(delta)) > 1 {
		t.Errorf("view and adjacent icon button center offset = %g, want at most 1", delta)
	}
	if gap, iconGap := find.X-view.X-view.W, search.X-find.X-find.W; math.Abs(float64(gap-iconGap)) > 1 {
		t.Errorf("view and icon button gaps = %g and %g, want matching spacing", gap, iconGap)
	}

	// Scan the edge bands away from the text and icon. The toolbar's
	// right padding gives us a background sample on each scanline.
	left, top := int(view.X*scale), int(view.Y*scale)
	right, bottom := int((view.X+view.W)*scale), int((view.Y+view.H)*scale)
	const inset = 5 * scale
	for _, edge := range []image.Rectangle{
		image.Rect(left+inset, top, right-inset, top+2*scale),
		image.Rect(left+inset, bottom-2*scale, right-inset, bottom),
		image.Rect(left, top+inset, left+2*scale, bottom-inset),
		image.Rect(right-2*scale, top+inset, right, bottom-inset),
	} {
		for y := edge.Min.Y; y < edge.Max.Y; y++ {
			bg := frame.RGBAAt(frame.Bounds().Dx()-4, y)
			for x := edge.Min.X; x < edge.Max.X; x++ {
				if got := frame.RGBAAt(x, y); got != bg {
					t.Fatalf("idle button edge at (%d, %d) = %v, want toolbar background %v", x, y, got, bg)
				}
			}
		}
	}
}

func TestFileViewButtonInteraction(t *testing.T) {
	const scale = 2
	d := newFileViewToolbarDriver(scale)
	d.Settle()
	view := fileViewToolbarButton(t, d, "fileWorkspace.view").Bounds
	find := fileViewToolbarButton(t, d, "fileWorkspace.quickOpen").Bounds
	viewPoint := geom.Pt(view.X+view.W/2, view.Y+view.H/2)
	findPoint := geom.Pt(find.X+find.W/2, find.Y+find.H/2)
	y := int(viewPoint.Y * scale)
	viewX := int((view.X + 3) * scale)
	idle := d.Image().RGBAAt(viewX, y)
	d.Move(findPoint)
	hover := d.Image().RGBAAt(int((find.X+3)*scale), int(findPoint.Y*scale))
	d.Move(viewPoint)
	if got := d.Image().RGBAAt(viewX, y); got != hover || got == idle {
		t.Errorf("view hover background = %v, want icon hover background %v", got, hover)
	}
	d.Inject(input.Pointer{Kind: input.Press, Pos: viewPoint})
	if got := d.Frame().RGBAAt(viewX, y); got != hover {
		t.Errorf("view pressed background = %v, want %v", got, hover)
	}
	d.Inject(input.Pointer{Kind: input.Release, Pos: viewPoint})
	d.Settle()
	d.Move(geom.Pt(0, 0))
	if got := d.Image().RGBAAt(viewX, y); got != hover {
		t.Errorf("view open background away from pointer = %v, want %v", got, hover)
	}
	if node := fileViewToolbarButton(t, d, "fileWorkspace.view"); !node.States.Has(a11y.Expanded) {
		t.Fatal("pointer activation did not open the view menu")
	}
	d.Key(input.KeyEscape, 0)
	d.Key(input.KeyTab, 0)
	d.Key(input.KeyTab, input.ModShift)
	if node := fileViewToolbarButton(t, d, "fileWorkspace.view"); !node.States.Has(a11y.Focused) {
		t.Fatal("keyboard navigation did not focus the view button")
	}
	x := int((view.X + view.W/2) * scale)
	edgeY := int(view.Y*scale) + 1
	frame := d.Image()
	if frame.RGBAAt(x, edgeY) == frame.RGBAAt(frame.Bounds().Dx()-4, edgeY) {
		t.Error("keyboard focus ring is missing")
	}
	d.Key(input.KeyEnter, 0)
	if node := fileViewToolbarButton(t, d, "fileWorkspace.view"); !node.States.Has(a11y.Expanded) {
		t.Fatal("keyboard activation did not open the view menu")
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

func TestFileFilterMatchesHeaderHeight(t *testing.T) {
	var state workspaceSearchQuery
	label := i18n.Text("fileWorkspace.filter")
	d := ui.NewDriver(func(c *ui.Context) {
		ui.Row(c, func() {
			ui.Row(c, func() {
				compactFilter(c, func() { workspaceNameField(c, label, &state, layout.W(200), layout.Shrink(1), layout.MinW(120)) })
			}).Semantics(a11y.RoleGroup, "filter frame")
		})
	}, ui.DriverOptions{Width: 600, Height: 100, Accessibility: true})
	d.Settle()
	node, ok := d.A11yFind(a11y.RoleGroup, "filter frame")
	if !ok {
		t.Fatalf("missing filter in %s", d.AccessibilityTree().Dump())
	}
	if node.Bounds.H != workspaceFilterHeight || node.Bounds.W > 200 {
		t.Fatalf("filter is %vx%v, want height %d and at most 200 wide", node.Bounds.W, node.Bounds.H, workspaceFilterHeight)
	}
}
