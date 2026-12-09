package window

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

func TestTabActionLayoutAndEvidence(t *testing.T) {
	phase := os.Getenv("OHTTY_TAB_ACTIONS_PHASE")
	if phase == "" {
		phase = "after"
	}
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			session := model.Session{ID: "demo", Name: "主目录 · zsh · #2", Dir: "/workspace", ActiveTab: "12"}
			for i := 1; i <= 12; i++ {
				session.Tabs = append(session.Tabs, model.Tab{ID: fmt.Sprint(i), Name: fmt.Sprintf("zsh · ~ %d", i), Kind: model.TerminalTab})
			}
			w := Window{state: model.State{Sessions: []model.Session{session}}}
			w.showSession(session.ID)
			d := ui.NewDriver(w.page, ui.DriverOptions{Width: 1100, Height: 420, Theme: configuredWorkspaceTheme(dark, terminalAppearance{}), Accessibility: true})
			d.Settle()
			d.Settle()
			if evidence := os.Getenv("OHTTY_TAB_ACTIONS_EVIDENCE"); evidence != "" {
				file, err := os.Create(filepath.Join(evidence, phase+"-"+name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				if err := png.Encode(file, d.Frame()); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "before" {
				return
			}
			if _, ok := d.A11yFind(a11y.RoleButton, "全部打开的标签"); !ok {
				t.Fatal("missing overflow list for overflowing tabs")
			}
			left, leftOK := d.A11yFind(a11y.RoleButton, "新建标签页")
			right, rightOK := d.A11yFind(a11y.RoleButton, "新建标签页选项")
			if !leftOK || !rightOK || left.Bounds.H != tabPillHeight || right.Bounds.H != tabPillHeight ||
				left.Bounds.Y != right.Bounds.Y || right.Bounds.X-left.Bounds.X-left.Bounds.W > 1 {
				t.Fatalf("split controls are not adjacent and aligned: %v / %v", left, right)
			}
		})
	}
}
