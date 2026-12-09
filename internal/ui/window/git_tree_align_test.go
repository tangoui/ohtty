package window

import (
	"image/color"
	"math"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

// In the changes tree a folder's chevron sits in the checkbox column of the
// files beneath it, so the levels line up.
func TestGitTreeChevronAlignsWithCheckboxes(t *testing.T) {
	w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.GitV1}}}
	g := &w.inspection.git
	g.status = &ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{
		{Path: []byte("docs/a.txt"), Worktree: "?"},
		{Path: []byte("docs/b.txt"), Worktree: "?"},
	}}
	g.workbench.tree = true
	th := theme.Shadcn()
	tuneWindowTheme(th)
	d := ui.NewDriver(func(c *ui.Context) { ui.Column(c, func() { w.gitWorkbenchChanges(c, nil) }, layout.Fill()) },
		ui.DriverOptions{Width: 360, Height: 300, Theme: th, Accessibility: true})
	img := d.Settle()
	box, ok := d.A11yFind(a11y.RoleCheckbox, gitActionLabel(ipc.GitStage)+" a.txt")
	if !ok {
		t.Fatal("missing the file checkbox")
	}
	dir, ok := d.A11yFind(a11y.RoleButton, "docs")
	if !ok {
		t.Fatal("missing the folder row")
	}
	// The chevron is the first ink at the left of the folder row.
	r := dir.Bounds
	plain := img.RGBAAt(int(r.X+r.W)-2, int(r.Y)+2)
	left, right := -1, -1
	for x := int(r.X); x < int(r.X)+40; x++ {
		for y := int(r.Y) + 4; y < int(r.Y+r.H)-4; y++ {
			if ink(img.RGBAAt(x, y), plain) {
				if left < 0 {
					left = x
				}
				right = x
				break
			}
		}
		if left >= 0 && right < x-2 {
			break // past the chevron
		}
	}
	chevron := float64(left+right+1) / 2
	check := float64(box.Bounds.X + box.Bounds.W/2)
	if left < 0 || math.Abs(chevron-check) > 1.5 {
		t.Fatalf("chevron centred at x=%.1f, checkboxes at x=%.1f", chevron, check)
	}
}

func ink(c, background color.RGBA) bool {
	d := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	return d(c.R, background.R)+d(c.G, background.G)+d(c.B, background.B) > 120
}
