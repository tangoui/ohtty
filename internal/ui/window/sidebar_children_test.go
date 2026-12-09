package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestSidebarHasChildren(t *testing.T) {
	leaf := func(id string) *model.Node { return &model.Node{PaneID: id} }
	for _, tc := range []struct {
		name string
		tabs []model.Tab
		want bool
	}{
		{"empty", nil, false},
		{"one tab", []model.Tab{{ID: "a", Root: leaf("p")}}, false},
		{"one split tab", []model.Tab{{ID: "a", Root: &model.Node{First: leaf("p"), Second: leaf("q")}}}, true},
		{"two tabs", []model.Tab{{ID: "a", Root: leaf("p")}, {ID: "b", Root: leaf("q")}}, true},
	} {
		if got := sidebarHasChildren(model.Session{Tabs: tc.tabs}); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
