package window

import (
	"encoding/json"
	"testing"

	"github.com/tangoui/tango/ui/theme"
)

func TestTerminalSchemePreferencesAndPresets(t *testing.T) {
	var settings windowSettings
	if err := json.Unmarshal([]byte(`{"appearance":"dark","terminalFontSize":16,"sidebarWidth":287}`), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.TerminalFontSize != 16 || settings.SidebarWidth != 287 || settings.Appearance != "dark" {
		t.Fatalf("legacy fields changed: %+v", settings)
	}
	p := settings.TerminalAppearance
	if len(builtinTerminalSchemes) != 12 || p.scheme(false).Background != "#fafafa" || p.scheme(true).Background != "#1e1f22" {
		t.Fatal("default schemes diverge from the approved gallery")
	}
	for _, scheme := range builtinTerminalSchemes {
		if !scheme.valid() {
			t.Fatalf("invalid builtin: %+v", scheme)
		}
	}
	p.DarkID = "solarized-dark"
	scheme := p.scheme(true)
	if got := p.effectiveScheme(true).Palette[0]; got != theme.Hex(scheme.Palette[0]) {
		t.Fatal("default contrast must preserve the selected preset")
	}
	p.MinimumContrast = 4.5
	if got := p.effectiveScheme(true); theme.ContrastRatio(got.Palette[0], got.Background) < 4.5 {
		t.Fatal("enabled contrast did not adjust the ANSI palette")
	}
	p.DarkID = "missing"
	if p.scheme(true).ID != "ohssh-dark" {
		t.Fatal("unknown scheme did not fall back to the dark default")
	}
}

func TestWorkspaceAppearanceKeepsTerminalAndWindowIndependent(t *testing.T) {
	prefs := terminalAppearance{DarkID: "dracula", Accent: "#2563eb"}
	plain := configuredWorkspaceTheme(true, prefs)
	if plain.BgLayout != configuredWorkspaceTheme(true, terminalAppearance{}).BgLayout {
		t.Fatal("terminal scheme changed window chrome without opt-in")
	}
	if plain.Primary.Base != theme.Hex("#2563eb") {
		t.Fatal("accent did not reach the window theme")
	}
	prefs.WindowFollows = true
	tinted := configuredWorkspaceTheme(true, prefs)
	if tinted.BgLayout == plain.BgLayout || plain.Dark != tinted.Dark || prefs.effectiveScheme(true).Background != theme.Hex("#282a36") {
		t.Fatal("window tint changed appearance mode or terminal background")
	}
}
