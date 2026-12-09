package window

import (
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/layout"
)

// draftDismiss keeps the original panel open while the user decides
// whether to discard its draft. Dismissing the confirmation keeps editing.
type draftDismiss struct {
	confirm bool
}

func (d *draftDismiss) finish(c *ui.Context, open *bool, dismissed, dirty bool) {
	if dismissed && dirty {
		*open, d.confirm = true, true
	}
	if !d.confirm {
		return
	}
	dialog := adaptiveModal(c, &d.confirm, i18n.Text("draft.discardTitle"), confirmWidth).
		Centered().Danger().OkText(i18n.Text("draft.discard")).CancelText(i18n.Text("draft.keepEditing")).
		Body(func() {})
	if dialog.Ok() && !dialog.Cancelled() {
		*open, d.confirm = false, false
		c.Invalidate()
	}
}

// popupBackdrop places an invisible hit layer under an anchored popup
// so Tango can dismiss it without delivering the press to the page.
// The anchor remains available to the popup's own trigger.
func popupBackdrop(c *ui.Context, anchor geom.Rect) {
	ui.Key(c, "popup-backdrop", func() {
		w, h := c.Size().W, c.Size().H
		anchor = anchor.Intersect(geom.Rect{W: w, H: h})
		if anchor.Empty() {
			ui.Overlay(c, ui.OverlayOptions{Place: ui.ScreenFill}, func() {})
			return
		}
		for _, r := range []geom.Rect{
			{W: w, H: anchor.Y},
			{Y: anchor.Bottom(), W: w, H: h - anchor.Bottom()},
			{Y: anchor.Y, W: anchor.X, H: anchor.H},
			{X: anchor.Right(), Y: anchor.Y, W: w - anchor.Right(), H: anchor.H},
		} {
			if !r.Empty() {
				ui.Overlay(c, ui.OverlayOptions{Place: ui.ScreenTopLeft, ShiftX: r.X, ShiftY: r.Y}, func() {}, layout.W(r.W), layout.H(r.H))
			}
		}
	})
}

func popupControl(c *ui.Context, draw func() bool) {
	anchor := ui.Row(c, nil, layout.Middle(), layout.NoStretch())
	open := ui.State[bool](c, anchor.ID(), nil)
	anchor.Body(func() {
		if *open {
			popupBackdrop(c, anchor.Rect())
		}
		*open = draw()
	})
}

func dismissibleDropdown(c *ui.Context, menu *ui.DropdownW, trigger func()) *ui.DropdownW {
	popupControl(c, func() bool {
		menu.Body(trigger)
		return menu.IsOpen()
	})
	return menu
}

func dismissibleSelect(c *ui.Context, draw func() *ui.SelectW) (changed bool) {
	popupControl(c, func() bool {
		field := draw()
		changed = field.Changed()
		return field.IsOpen()
	})
	return changed
}

func dismissibleColorPicker(c *ui.Context, draw func() *ui.ColorPickerW) (changed bool) {
	popupControl(c, func() bool {
		field := draw()
		changed = field.Changed()
		return field.IsOpen()
	})
	return changed
}

// Tango renders context menus in its global layer after the page.
const contextMenuOwnerKey ui.ID = 0x6f68747479636d

func contextMenuAt(c *ui.Context, owner ui.ID, point geom.Point, items []ui.MenuItem, selectItem func(string)) {
	contextMenuAtWith(c, owner, point, items, selectItem, ui.ContextMenuOptions{})
}

func contextMenuAtWith(c *ui.Context, owner ui.ID, point geom.Point, items []ui.MenuItem, selectItem func(string), opts ui.ContextMenuOptions) {
	*ui.State[ui.ID](c, contextMenuOwnerKey, nil) = owner
	ui.ContextMenuAtWith(c, owner, point, items, selectItem, opts)
}

func contextMenuBackdrop(c *ui.Context) {
	owner := *ui.State[ui.ID](c, contextMenuOwnerKey, nil)
	if owner != 0 && ui.ContextMenuOpen(c, owner) {
		popupBackdrop(c, geom.Rect{})
	}
}
