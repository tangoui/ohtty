package codex

import (
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// Codex rejects the \\ escape in -c values ("C:\\Users" is read as a plain
// string), so every value ohtty passes there must be valid TOML without it.
func TestTomlStringForCodexOverrides(t *testing.T) {
	for _, value := range []string{
		`C:\Users\admin\AppData\Local\Temp\Old App's\ohtty.exe`,
		`a "quoted" word`,
		"line\nbreak\ttab\x7f",
		"中文路径\\ohtty.exe",
		"",
	} {
		encoded := tomlString(value)
		if strings.Contains(encoded, `\\`) {
			t.Errorf("tomlString(%q) = %s uses the \\\\ escape", value, encoded)
		}
		var got struct{ V string }
		if err := toml.Unmarshal([]byte("V = "+encoded), &got); err != nil || got.V != value {
			t.Errorf("tomlString(%q) = %s decodes to %q, %v", value, encoded, got.V, err)
		}
	}
}
