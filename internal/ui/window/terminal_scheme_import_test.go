package window

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"howett.net/plist"
)

func TestTerminalSchemeImportFormats(t *testing.T) {
	cases := []struct {
		name, data, background, foreground, palette string
		count                                       int
	}{
		{"Brand.itermcolors", `<?xml version="1.0"?><plist version="1.0"><dict>
<key>Background Color</key><dict><key>Red Component</key><real>0.0</real><key>Green Component</key><real>0.0</real><key>Blue Component</key><real>0.0</real></dict>
<key>Foreground Color</key><dict><key>Red Component</key><real>1.0</real><key>Green Component</key><real>1.0</real><key>Blue Component</key><real>1.0</real></dict>
</dict></plist>`, "#000000", "#ffffff", "#f87171", 1},
		{"Ghost", "# a comment\nbackground = #112233\nforeground = #eeeedd\npalette = 1=#123abc\n", "#112233", "#eeeedd", "#123abc", 1},
		{"settings.json", `{"schemes":[{"name":"example // intact","background":"#fafafa", "foreground":"#111111","red":"#123abc",}, // first
{"name":"other","background":"#161616","foreground":"#dadada"},],}`, "#fafafa", "#111111", "#123abc", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseTerminalSchemes(tc.name, []byte(tc.data))
			if err != nil || len(got) != tc.count {
				t.Fatalf("parse = %v, %v", got, err)
			}
			if s := got[0]; !s.valid() || s.Background != tc.background || s.Foreground != tc.foreground || s.Palette[1] != tc.palette {
				t.Fatalf("scheme = %+v", s)
			}
		})
	}
	for _, bad := range []string{"background = #ff0000\nforeground = #xyzxyz", "palette = 29=#aaaaaa", `{"name":"bad","foreground":"#ffffff"}`} {
		if schemes, err := parseTerminalSchemes("bad", []byte(bad)); err == nil || len(schemes) != 0 {
			t.Errorf("invalid input parsed: %q", bad)
		}
	}
}

func TestTerminalSchemeImportBinaryAndPersistence(t *testing.T) {
	color := func(r, g, b float64) map[string]float64 {
		return map[string]float64{"Red Component": r, "Green Component": g, "Blue Component": b}
	}
	data, err := plist.Marshal(map[string]map[string]float64{
		"Background Color": color(1, 1, 1),
		"Foreground Color": color(0, 0, 0),
		"Ansi 1 Color":     color(1, 0, 0),
	}, plist.BinaryFormat)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	name := filepath.Join(root, "Binary.itermcolors")
	if err := os.WriteFile(name, data, 0400); err != nil {
		t.Fatal(err)
	}
	schemes, err := readTerminalSchemes(name)
	if err != nil || len(schemes) != 1 || schemes[0].Palette[1] != "#ff0000" {
		t.Fatalf("binary import: %+v, %v", schemes, err)
	}
	profile := ipc.Profile{Root: filepath.Join(root, "profile")}
	manager := NewManager(nil, profile, nil)
	window := Window{manager: manager}
	window.importTerminalScheme(schemes[0], false)
	reopened := NewManager(nil, profile, nil)
	if got := reopened.sidebar.TerminalAppearance.scheme(false); got != schemes[0] {
		t.Fatalf("reopened scheme = %+v, want %+v", got, schemes[0])
	}
	if untouched, err := os.ReadFile(name); err != nil || !bytes.Equal(untouched, data) {
		t.Fatal("import changed the source file")
	}
	if _, err := parseTerminalSchemes("bad", make([]byte, maxTerminalSchemeBytes+1)); err == nil {
		t.Fatal("oversized file accepted")
	}
}
