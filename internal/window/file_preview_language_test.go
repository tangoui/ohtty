package window

import (
	"testing"

	"github.com/tangoui/tango/ui/editor"
)

func TestFilePreviewHighlightsCommonConfigFiles(t *testing.T) {
	for name, want := range map[string]string{
		"mincode-tango-parity/ai/perf-delivery/build.json": "json",
		"tsconfig.json": "jsonc",
		"Cargo.toml":    "toml",
		"fix.diff":      "diff",
		"Makefile":      "makefile",
		"go.mod":        "go-mod",
	} {
		m := editor.NewModel(name, "", editor.DefaultRegistry())
		if got := m.Language(); got != want {
			t.Errorf("%s: language %q, want %q", name, got, want)
		}
		if m.Highlighter() == nil {
			t.Errorf("%s: no highlighter", name)
		}
	}
}
