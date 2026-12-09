package window

import (
	"slices"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestQuickOpenRecentFiles(t *testing.T) {
	var pref inspectionPreference
	for _, name := range []string{"first.go", "2.go", "3.go", "4.go", "5.go", "6.go", "7.go", "8.go", "9.go", "10.go", "11.go", "5.go"} {
		pref.rememberOpenedFile("/project", name)
	}
	paths := func(root string, hidden bool) []string {
		var result []string
		for _, name := range pref.recentFiles(root, hidden) {
			result = append(result, string(name))
		}
		return result
	}
	want := []string{"5.go", "11.go", "10.go", "9.go", "8.go", "7.go", "6.go", "4.go", "3.go", "2.go"}
	if got := paths("/project", false); !slices.Equal(got, want) {
		t.Fatalf("recent files = %v, want %v", got, want)
	}
	if got := paths("/other", false); len(got) != 0 {
		t.Fatalf("another root inherited %v", got)
	}
	pref.rememberOpenedFile("/project", "src/.cache/secret.txt")
	if got := paths("/project", false); slices.Contains(got, "src/.cache/secret.txt") {
		t.Fatalf("hidden file appears in %v", got)
	}
	if got := paths("/project", true); len(got) == 0 || got[0] != "src/.cache/secret.txt" {
		t.Fatalf("hidden file missing from %v", got)
	}
}

func TestQuickOpenHighlightRanges(t *testing.T) {
	match := ipc.FileMatch{Text: "配置Main.go", Ranges: []ipc.FileMatchRange{
		{Start: 0, End: 3}, {Start: 6, End: 7}, {Start: 11, End: 13},
	}}
	spans := workspaceHighlight(match)
	var marked []string
	for _, span := range spans {
		if span.Mark {
			marked = append(marked, span.Text)
		}
	}
	if want := []string{"配", "M", "go"}; !slices.Equal(marked, want) {
		t.Fatalf("marked spans = %q, want %q", marked, want)
	}
}
