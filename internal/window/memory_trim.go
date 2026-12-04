package window

import (
	"runtime/debug"
	"time"

	"github.com/tangoui/tango"
	"github.com/tangoui/tango/ui/text"
)

// hiddenTrimDelay is how long a window must stay out of sight before it
// gives back its rebuildable render caches. A quick switch away and back
// keeps them; the first frame after a trim rebuilds glyphs and atlases.
const hiddenTrimDelay = 20 * time.Second

// hiddenTrim releases a window's caches once per stretch out of sight.
type hiddenTrim struct {
	after   func(time.Duration, func()) func() bool
	pending func() bool
	trimmed bool
	gen     uint64
}

// update records whether the window can be seen. trim runs (on the caller's
// thread, through post) when the window stayed hidden for hiddenTrimDelay.
func (h *hiddenTrim) update(hidden bool, post func(func()), trim func()) {
	if !hidden {
		h.cancel()
		h.trimmed = false
		return
	}
	if h.trimmed || h.pending != nil {
		return
	}
	after := h.after
	if after == nil {
		after = func(d time.Duration, fn func()) func() bool { return time.AfterFunc(d, fn).Stop }
	}
	h.gen++
	gen := h.gen
	h.pending = after(hiddenTrimDelay, func() {
		post(func() {
			if h.gen != gen || h.pending == nil {
				return
			}
			h.pending, h.trimmed = nil, true
			trim()
		})
	})
}

func (h *hiddenTrim) cancel() {
	if h.pending != nil {
		h.pending()
		h.pending = nil
	}
	h.gen++
}

func windowHidden(surface *tango.Surface) bool {
	return surface == nil || !surface.IsVisible() || surface.State() == tango.StateMinimized || !attentionOnScreen(surface)
}

func (w *Window) watchHiddenTrim() {
	runner := w.runner
	if w.surface == nil || runner == nil || w.manager == nil || w.manager.app == nil {
		return
	}
	w.hiddenTrim.update(windowHidden(w.surface), w.manager.app.Post, func() {
		if w.ctx.Err() != nil || runner == nil {
			return
		}
		// Shaped text and font chains are shared by every window: drop them
		// only when no window is in sight.
		shared := true
		for _, other := range w.manager.windows {
			shared = shared && windowHidden(other.surface)
		}
		if shared {
			text.TrimFontCaches()
		}
		runner.Post(func() {
			runner.TrimCaches()
			debug.FreeOSMemory()
		})
	})
}
