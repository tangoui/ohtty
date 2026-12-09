package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

func TestFileEditorTabsLayout(t *testing.T) {
	previous := i18n.Current()
	i18n.SetCurrent(i18n.English)
	t.Cleanup(func() { i18n.SetCurrent(previous) })
	var w Window
	var group fileTabGroup
	group.commitOpen(group.planOpen("a.go", fileFixedTab))
	group.commitOpen(group.planOpen("b.go", filePreviewTab))
	for _, width := range []float32{1100, 1440} {
		d := ui.NewDriver(func(c *ui.Context) { w.fileEditorTabs(c, &group) }, ui.DriverOptions{Width: width, Height: 400, Accessibility: true})
		d.Settle()
		strip, ok := d.A11yFind(a11y.RoleTabList, "File tabs")
		if !ok || strip.Bounds.H > tabPillHeight {
			t.Fatalf("file tabs do not fit: %+v", strip)
		}
		active, ok := d.A11yFind(a11y.RoleTab, "b.go")
		if !ok || !active.States.Has(a11y.Selected) || active.Description == "" {
			t.Fatalf("missing selected preview semantics: %+v", active)
		}
	}
}

func TestFileTreeTabClicks(t *testing.T) {
	if fileTreeOpenMode(1) != filePreviewTab || fileTreeOpenMode(2) != fileFixedTab {
		t.Fatal("the tree must preview on single click and pin on double click")
	}
}
