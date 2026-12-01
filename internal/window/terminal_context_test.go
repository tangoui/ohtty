package window

import (
	"path/filepath"
	"testing"
)

func TestTerminalMenuAvailability(t *testing.T) {
	single := terminalMenuState{running: true, connected: true, files: true, display: true}
	for _, test := range []struct {
		name              string
		state             terminalMenuState
		disabled, enabled []string
	}{
		{"single with no selection", single, []string{"copy", "maximize"}, []string{"select", "paste", "split-right", "close"}},
		{"maximized with selection", terminalMenuState{selected: true, running: true, connected: true, multiple: true, maximized: true}, []string{"split-right", "split-down"}, []string{"copy", "maximize"}},
		{"exited", terminalMenuState{connected: true, selected: true, multiple: true}, []string{"paste"}, []string{"copy", "maximize", "close"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			items := map[string]bool{}
			for _, item := range terminalMenuItems(test.state) {
				items[item.Key] = item.Disabled
			}
			for _, key := range test.disabled {
				if disabled, found := items[key]; !found || !disabled {
					t.Errorf("%q should be disabled", key)
				}
			}
			for _, key := range test.enabled {
				if disabled, found := items[key]; !found || disabled {
					t.Errorf("%q should be enabled", key)
				}
			}
		})
	}
}

func TestTerminalSelectionRecognizesLocalPathsAndWebLinks(t *testing.T) {
	root := t.TempDir()
	for _, example := range []struct{ text, link, path string }{
		{"https://example.test/user", "https://example.test/user", ""},
		{filepath.Join(root, "notes.md"), "", "notes.md"},
		{"./folder/readme.md", "", "folder/readme.md"},
		{"../outside.txt", "", ""},
		{"hello world", "", ""},
		{"a\nb", "", ""},
	} {
		link, path := terminalMenuSelection(example.text, root, root)
		if link != example.link || path != example.path {
			t.Errorf("%q returned %q and %q", example.text, link, path)
		}
	}
}
