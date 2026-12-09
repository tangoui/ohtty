package window

import (
	"testing"

	"github.com/tangoui/tango"
)

func TestVisibleAttentionPane(t *testing.T) {
	for _, tc := range []struct {
		name, selected, rendered, want string
		focused, visible, onScreen     bool
		state                          tango.WindowState
	}{
		{name: "foreground visible pane", selected: "target", rendered: "target", want: "target", focused: true, visible: true, onScreen: true},
		{name: "foreground other tab", selected: "other", rendered: "target", focused: true, visible: true, onScreen: true},
		{name: "background selected pane", selected: "target", rendered: "target", visible: true, onScreen: true},
		{name: "minimized", selected: "target", rendered: "target", focused: true, visible: true, onScreen: true, state: tango.StateMinimized},
		{name: "other Space", selected: "target", rendered: "target", focused: true, visible: true},
		{name: "hidden", selected: "target", rendered: "target", focused: true, onScreen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			visible := canSeeAttentionWindow(tc.focused, tc.visible, tc.onScreen, tc.state)
			if got := visibleAttentionPane(visible, tc.selected, tc.rendered); got != tc.want {
				t.Fatalf("focused attention pane = %q, want %q", got, tc.want)
			}
		})
	}
}
