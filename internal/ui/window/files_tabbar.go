package window

import (
	"path"
	"slices"
	"strconv"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

const fileTabHeight = 26

func (w *Window) fileEditorTabs(c *ui.Context, group *fileTabGroup) {
	if len(group.tabs) == 0 {
		return
	}
	var selected geom.Rect
	scroll := ui.ScrollH(c, func() {
		ui.Row(c, func() {
			for _, entry := range slices.Clone(group.tabs) {
				if !group.contains(entry) {
					continue
				}
				ui.Key(c, strconv.FormatUint(entry.id, 10), func() {
					rect := w.drawFileTab(c, group, entry)
					if group.active == entry {
						selected = rect
					}
				})
			}
		}, layout.H(fileTabHeight), layout.Gap(3), layout.Middle())
	}, layout.H(fileTabHeight), layout.Shrink(0), layout.MinW(0), layout.Self(layout.AlignStretch))
	scroll.Semantics(a11y.RoleTabList, i18n.Text("fileWorkspace.editorTabs"))
	w.wheelTabs(c, scroll)
	view := scroll.Rect()
	if group.revealActive && view.W > 0 && selected.W > 0 {
		offset, _ := scroll.PaintedOffset()
		if selected.X < view.X {
			scroll.ScrollTo(max(0, offset+float64(selected.X-view.X)), 0)
		} else if selected.Right() > view.Right() {
			scroll.ScrollTo(offset+float64(selected.Right()-view.Right()), 0)
		}
		group.revealActive = false
	}
}

func (w *Window) drawFileTab(c *ui.Context, group *fileTabGroup, entry *fileTab) geom.Rect {
	label := inspectLabel(path.Base(entry.path))
	description := inspectLabel(entry.path)
	if !entry.fixed {
		description += " · " + i18n.Text("fileWorkspace.previewTab")
	}
	dirty := entry.document.dirty()
	if dirty {
		description += " · " + i18n.Text("fileWorkspace.unsaved")
	}
	tab := ui.Div(c, layout.Dir(layout.Row), layout.H(fileTabHeight), layout.MinW(74), layout.MaxW(172),
		layout.Middle(), layout.Gap(4), layout.PadVH(0, 5), layout.Shrink(0)).
		Radius(c.Theme.RadiusSM).Semantics(a11y.RoleTab, label).A11yState(a11y.Selectable)
	tab.A11y(func(node *a11y.Node) { node.Description = description })
	hit := tab.Focusable(input.CursorPointer)
	if group.active == entry {
		tab.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
	} else if hit.Hovered {
		tab.Bg(c.Theme.ItemHoverBg)
	}
	if hit.FocusVisible {
		tab.Border(1, c.Theme.FocusRing)
	}
	var closeHit bool
	tab.Body(func() {
		title := ui.Text(c, label).Size(c.Theme.FontSizeSM).NoWrap().Ellipsis().Layout(layout.MinW(0), layout.Grow(1))
		if !entry.fixed {
			title.Italic()
		}
		if group.active != entry {
			title.Secondary()
		}
		closeBox := ui.Div(c, layout.W(18), layout.H(18), layout.Shrink(0), layout.Center()).
			Semantics(a11y.RoleButton, i18n.Text("fileWorkspace.closeTab", "name", label))
		close := closeBox.Focusable(input.CursorPointer)
		closeHit = close.Clicked
		closeBox.Body(func() {
			if dirty && !hit.Hovered && !close.Hovered && !close.Focused {
				ui.Text(c, "●").Size(9).Color(c.Theme.Primary.Base)
			} else {
				ui.Icon(c, icon.Close).Size(10).Color(c.Theme.TextSecondary)
			}
		})
		if close.FocusVisible {
			closeBox.Border(1, c.Theme.FocusRing)
		}
	})
	if closeHit {
		w.closeWorkspaceFile(group, entry)
	} else if hit.Clicked {
		w.selectWorkspaceFile(group, entry)
	}
	for _, key := range c.KeysFor(tab.ID()) {
		if key.Down && (key.Key == input.KeyLeft || key.Key == input.KeyRight) && group.contains(entry) {
			index := slices.Index(group.tabs, entry)
			step := 1
			if key.Key == input.KeyLeft {
				step = -1
			}
			w.selectWorkspaceFile(group, group.tabs[(index+step+len(group.tabs))%len(group.tabs)])
		}
	}
	return tab.Rect()
}

func (w *Window) closeWorkspaceFile(group *fileTabGroup, tab *fileTab) {
	if group.changingRoot {
		return
	}
	apply := func(bool) { w.removeWorkspaceFile(group, tab) }
	if (tab.document.dirty() || tab.document.saving) &&
		w.confirmFileLeave([]workspaceLeaveTarget{{group, tab}}, true, apply) {
		return
	}
	apply(false)
}

func (w *Window) removeWorkspaceFile(group *fileTabGroup, tab *fileTab) {
	if !group.contains(tab) {
		return
	}
	active := w.activeFileGroup() == group && group.active == tab
	if active {
		w.inspection.stopActiveDocumentRead()
	}
	group.remove(tab)
	if !active {
		w.persistFileTabs(group)
		w.invalidate()
		return
	}
	if group.active == nil {
		w.inspection.stopActiveDocumentRead()
		w.inspection.files.activeDocument = nil
		w.persistFileTabs(group)
	} else {
		w.selectWorkspaceFile(group, group.active)
	}
	w.invalidate()
}

func fileTreeOpenMode(clicks int) fileOpenMode {
	if clicks >= 2 {
		return fileFixedTab
	}
	return filePreviewTab
}
