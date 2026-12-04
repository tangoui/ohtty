package window

import "github.com/tangoui/tango"

func canSeeAttentionWindow(focused, visible, onScreen bool, state tango.WindowState) bool {
	return focused && visible && onScreen && state != tango.StateMinimized
}

func (w *Window) attentionWindowVisible() bool {
	surface := w.surface
	return surface != nil && canSeeAttentionWindow(surface.IsFocused(), surface.IsVisible(),
		attentionOnScreen(surface), surface.State())
}

func (w *Window) attentionWindowChanged(checkVisibility bool) {
	w.inputFocused = checkVisibility && w.attentionWindowVisible()
	if !w.inputFocused {
		w.setAttentionPane("")
	}
	w.manager.updateAttentionBadge()
	w.watchHiddenTrim()
	w.invalidate()
}

func visibleAttentionPane(foreground bool, selected, rendered string) string {
	if foreground && rendered == selected {
		return rendered
	}
	return ""
}

func (w *Window) reportRenderedAttentionPane() {
	w.setAttentionPane(visibleAttentionPane(w.inputFocused, w.view.pane, w.renderedAttentionPane))
}

func (w *Window) setAttentionPane(id string) {
	if w.attentionPane != id {
		if prior := w.terms[w.attentionPane]; prior != nil {
			prior.source.setFocused(false, false)
		}
		w.attentionPane = id
	}
	if current := w.terms[id]; current != nil {
		current.source.setFocused(true, id == w.notificationFocus)
	}
}
