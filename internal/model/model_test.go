package model

import (
	"math"
	"reflect"
	"testing"
)

func TestSplitClosePreservesOrder(t *testing.T) {
	s := Session{Root: &Node{PaneID: "a"}, Panes: []Pane{{ID: "a"}}}
	if err := s.Split("a", "ab", Across, Pane{ID: "b"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Split("a", "ac", Down, Pane{ID: "c"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Root.Leaves(); !reflect.DeepEqual(got, []string{"a", "c", "b"}) {
		t.Fatal(got)
	}
	for _, ratio := range []float64{0, 1, math.NaN()} {
		if err := s.ResizeSplit("ab", ratio); err == nil {
			t.Fatalf("accepted %v", ratio)
		}
	}
	if err := s.ResizeSplit("ab", .6); err != nil || s.Root.Ratio != .6 {
		t.Fatalf("resize: %v, %v", s.Root.Ratio, err)
	}
	if empty, err := s.ClosePane("a"); empty || err != nil {
		t.Fatalf("close a: %v %v", empty, err)
	}
	if got := s.Root.Leaves(); !reflect.DeepEqual(got, []string{"c", "b"}) {
		t.Fatal(got)
	}
	if _, err := s.ClosePane("b"); err != nil {
		t.Fatal(err)
	}
	if empty, err := s.ClosePane("c"); !empty || err != nil || s.Root != nil {
		t.Fatalf("last pane: %v %v", empty, err)
	}
}

func TestSplitRatioExtendsBeyondLegacyPercentLimits(t *testing.T) {
	if !validRatio(.06) || !validRatio(.94) || validRatio(0) || validRatio(1) {
		t.Fatal("expected any ratio strictly between 0 and 1")
	}
}
