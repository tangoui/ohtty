package window

import (
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/input"
)

func dividerPoint(t *testing.T, driver *ui.Driver, name string) geom.Point {
	t.Helper()
	bar, ok := driver.A11yFind(a11y.RoleSeparator, name)
	if !ok {
		t.Fatalf("missing divider %q", name)
	}
	return geom.Pt(float32(bar.Bounds.X+bar.Bounds.W/2), float32(bar.Bounds.Y+bar.Bounds.H/2))
}

func doubleClickDivider(driver *ui.Driver, p geom.Point) {
	driver.Click(p)
	driver.Inject(input.Pointer{Kind: input.Press, Pos: p, Clicks: 2})
	driver.Inject(input.Pointer{Kind: input.Release, Pos: p})
	driver.Settle()
}

func TestSidebarDividerBoundsResizeAndReset(t *testing.T) {
	profile := ipc.Profile{Root: filepath.Join(t.TempDir(), "profile")}
	manager := NewManager(nil, profile, nil)
	w := &Window{manager: manager}
	driver := ui.NewDriver(w.page, ui.DriverOptions{Width: 1140, Height: 720, Accessibility: true})
	driver.Settle()

	const name = "侧栏宽度"
	bar := dividerPoint(t, driver, name)
	end := geom.Pt(1050, bar.Y)
	driver.Inject(input.Pointer{Kind: input.Move, Pos: bar})
	driver.Inject(input.Pointer{Kind: input.Press, Pos: bar})
	driver.Frame()
	driver.Inject(input.Pointer{Kind: input.Move, Pos: end})
	driver.Frame()
	if got := dividerPoint(t, driver, name); got != bar {
		t.Fatalf("sidebar relaid out before release: %v, original %v", got, bar)
	}
	driver.Inject(input.Pointer{Kind: input.Release, Pos: end})
	driver.Settle()
	wide := dividerPoint(t, driver, name)
	if wide.X < 800 || wide.X > 820 {
		t.Fatalf("wide sidebar divider at %v", wide.X)
	}
	if got := readWindowSettings(profile).Workspaces[0].SidebarWidth; got < 800 {
		t.Fatalf("saved sidebar width = %v", got)
	}

	driver.Resize(900, 510)
	driver.Settle()
	if got := dividerPoint(t, driver, name).X; got < 565 || got > 580 {
		t.Fatalf("shrunk window divider at %v", got)
	}
	driver.Resize(1140, 720)
	driver.Settle()
	if got := dividerPoint(t, driver, name); got != wide {
		t.Fatalf("restored window divider at %v, want %v", got, wide)
	}

	driver.Drag(wide, geom.Pt(10, wide.Y))
	narrow := dividerPoint(t, driver, name)
	if narrow.X < 180 || narrow.X > 186 {
		t.Fatalf("narrow sidebar divider at %v", narrow.X)
	}
	doubleClickDivider(driver, narrow)
	if got := dividerPoint(t, driver, name).X; got < 250 || got > 256 {
		t.Fatalf("reset sidebar divider at %v", got)
	}
}

func TestInspectionWidthsPersistByPageAndFollowWindow(t *testing.T) {
	profile := ipc.Profile{Root: filepath.Join(t.TempDir(), "profile")}
	w := &Window{manager: NewManager(nil, profile, nil)}
	w.inspection.page = filesPage
	w.view.tab = "old-files"
	w.inspection.prefs = map[string]inspectionPreference{"old-files": {FilesWidth: 315, GitWidth: 280}}
	draw := func(c *ui.Context) { w.inspectionSplit(c, func() {}, func() {}) }
	driver := ui.NewDriver(draw, ui.DriverOptions{Width: 900, Height: 510, Accessibility: true})
	driver.Settle()
	const name = "列表与预览"
	if got := dividerPoint(t, driver, name).X; got != 318 {
		t.Fatalf("legacy files width: %v", got)
	}
	bar := dividerPoint(t, driver, name)
	driver.Drag(bar, geom.Pt(790, bar.Y))
	if got := dividerPoint(t, driver, name).X; got != 717 {
		t.Fatalf("preview minimum: divider x=%v", got)
	}
	chosen := w.pageSplit(filesPage)
	if chosen < .79 || chosen > .81 {
		t.Fatalf("stored ratio %v", chosen)
	}

	w.view.tab = "another-files"
	w.manager = NewManager(nil, profile, nil)
	driver.Settle()
	if got := dividerPoint(t, driver, name).X; got != 717 {
		t.Fatalf("restored page width on another tab: divider x=%v", got)
	}
	driver.Resize(1100, 510)
	driver.Frame()
	driver.Settle()
	if got, want := dividerPoint(t, driver, name).X, chosen*(1100-dividerSize)+dividerSize/2; got < want-1 || got > want+1 {
		t.Fatalf("divider after resize: %v, want %v", got, want)
	}
	w.inspection.page = gitPage
	driver.Settle()
	if got := w.pageSplit(gitPage); got != 0 {
		t.Fatalf("Git inherited custom files ratio %v", got)
	}
	w.inspection.page = filesPage
	driver.Settle()
	doubleClickDivider(driver, dividerPoint(t, driver, name))
	if got := readWindowSettings(profile).PageSplits[filesPage]; got != .34 {
		t.Fatalf("files reset ratio %v", got)
	}
}

func TestSidebarWidthSavedPerWindow(t *testing.T) {
	profile := ipc.Profile{Root: filepath.Join(t.TempDir(), "profile")}
	manager := NewManager(nil, profile, nil)
	first := &Window{manager: manager, slot: 0}
	second := &Window{manager: manager, slot: 1}
	first.setSidebarWidth(530)
	second.setSidebarWidth(193)
	saved := readWindowSettings(profile)
	if got := saved.Workspaces[0].SidebarWidth; got != 530 {
		t.Errorf("first sidebar width = %v", got)
	}
	if got := saved.Workspaces[1].SidebarWidth; got != 193 {
		t.Errorf("second sidebar width = %v", got)
	}
}

func TestTransferQueueDividerKeepsBottomSize(t *testing.T) {
	w := &Window{}
	w.inspection.page = string(model.SFTPTab)
	w.inspection.remoteFiles.queueOpen = true
	driver := ui.NewDriver(w.remoteFilesPage, ui.DriverOptions{Width: 900, Height: 620, Accessibility: true})
	driver.Frame()
	driver.Settle()
	const name = "传输队列高度"
	bar := dividerPoint(t, driver, name)
	driver.Drag(bar, geom.Pt(bar.X, 145))
	expanded := w.pageSplit("transferQueue")
	if expanded < 400 {
		t.Fatalf("expanded queue height = %v", expanded)
	}
	expandedAt := dividerPoint(t, driver, name)
	driver.Resize(900, 735)
	driver.Frame()
	driver.Settle()
	larger := dividerPoint(t, driver, name)
	if want := expandedAt.Y + 115; larger.Y != want {
		t.Fatalf("queue divider y=%v after increasing window height, want %v", larger.Y, want)
	}
	doubleClickDivider(driver, larger)
	if height := w.pageSplit("transferQueue"); height != 212 {
		t.Fatalf("reset queue height = %v", height)
	}
}
