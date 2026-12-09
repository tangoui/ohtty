package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

// Renaming a session edits its title in place; the focused field must sit
// inside the row, leaving the row's own background above and below it.
func TestSessionRenameFieldFitsRow(t *testing.T) {
	s := model.Session{ID: "s", Name: "mincode · claude", Dir: "/tmp", ActiveTab: "a", Tabs: []model.Tab{
		{ID: "a", Name: "claude", Kind: model.TerminalTab, Root: &model.Node{PaneID: "c"},
			Panes: []model.Pane{{ID: "c", Name: "claude", Status: model.Running, Command: model.Command{Kind: model.Shell}}}},
	}}
	w := &Window{state: model.State{Sessions: []model.Session{s}}, view: selection{session: "s", tab: "a", pane: "c"},
		renameID: "s", renameName: s.Name, renameFocus: true}
	d := ui.NewDriver(w.sidebar, ui.DriverOptions{Width: 300, Height: 400, Accessibility: true})
	img := d.Settle()
	row, ok := d.A11yFind(a11y.RoleButton, s.Name)
	if !ok {
		t.Fatal("missing the session row")
	}
	field, ok := d.A11yFind(a11y.RoleTextbox, "会话名称")
	if !ok {
		t.Fatal("missing the rename field")
	}
	// Scan down a column at the field's right end, past its text, for the
	// border's top and bottom lines.
	b := row.Bounds
	x := int(field.Bounds.X + field.Bounds.W - 4)
	plain := img.RGBAAt(int(b.X)+4, int(b.Y+b.H/2))
	top, bottom := -1, -1
	for y := int(b.Y) + 1; y < int(b.Y+b.H)-1; y++ { // inside the row's own edge
		if img.RGBAAt(x, y) != plain {
			if top < 0 {
				top = y
			}
			bottom = y
		}
	}
	if top < int(b.Y)+2 || bottom > int(b.Y+b.H)-3 || top-int(b.Y) != int(b.Y+b.H)-1-bottom {
		t.Fatalf("the field spans y=%d..%d, not centered inside the row %v", top, bottom, b)
	}
}
