package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestAttentionFallbackPresentation(t *testing.T) {
	current := model.AttentionEvent{SessionID: "s", TabID: "t", PaneID: "p", Sequence: 1, Unread: true, NotificationFallback: true}
	other := model.AttentionEvent{SessionID: "s", TabID: "other", PaneID: "q", Sequence: 2, Unread: true, NotificationFallback: true}
	next := model.Attention{Latest: map[string]model.AttentionEvent{"p": current, "q": other}}
	w := Window{}
	w.view.session, w.view.tab = "s", "t"
	w.attention = next

	w.inputFocused = true
	if got := w.newAttentionToast(model.Attention{}, next); got != other {
		t.Fatalf("foreground toast = %+v", got)
	}
	if got := w.newAttentionToast(next, next); got.Sequence != 0 {
		t.Fatalf("repeated snapshot produced a toast: %+v", got)
	}
	if got := w.attentionBadge(); got != "2" {
		t.Fatalf("foreground badge = %q", got)
	}
	w.inputFocused = false
	if got := w.newAttentionToast(model.Attention{}, next); got.Sequence != 0 {
		t.Fatalf("background produced a toast: %+v", got)
	}
	if got := w.attentionBadge(); got != "2" {
		t.Fatalf("background badge = %q", got)
	}
	other.Unread = false
	next.Latest["q"] = other
	if got := w.attentionBadge(); got != "1" {
		t.Fatalf("badge after reading = %q", got)
	}
}
