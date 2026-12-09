package window

import (
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui/terminal"
	"github.com/tangoui/tango/ui/theme"
)

type terminalScheme struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	nameKey    string
	Dark       bool       `json:"dark,omitempty"`
	Background string     `json:"background"`
	Foreground string     `json:"foreground"`
	Cursor     string     `json:"cursor"`
	Selection  string     `json:"selection"`
	Palette    [16]string `json:"palette"`
}

type terminalAppearance struct {
	LightID         string               `json:"lightScheme,omitempty"`
	DarkID          string               `json:"darkScheme,omitempty"`
	Accent          string               `json:"accent,omitempty"`
	WindowFollows   bool                 `json:"windowFollows,omitempty"`
	FontFamily      string               `json:"fontFamily,omitempty"`
	Cursor          terminal.CursorShape `json:"cursor,omitempty"`
	MinimumContrast float64              `json:"minimumContrast,omitempty"`
	Custom          []terminalScheme     `json:"customSchemes,omitempty"`
}

func (p terminalAppearance) schemes() []terminalScheme {
	schemes := slices.Clone(builtinTerminalSchemes)
	for i := range schemes {
		schemes[i] = localizedBuiltinScheme(schemes[i])
	}
	return append(schemes, p.Custom...)
}

func (p terminalAppearance) scheme(dark bool) terminalScheme {
	id, fallback := p.LightID, builtinTerminalSchemes[0]
	if dark {
		id, fallback = p.DarkID, builtinTerminalSchemes[1]
	}
	if scheme, ok := p.findScheme(id); ok {
		return scheme
	}
	return localizedBuiltinScheme(fallback)
}

func (p terminalAppearance) findScheme(id string) (terminalScheme, bool) {
	// Window and host configurations may still reference the old builtin IDs.
	switch id {
	case "ohssh-light":
		id = builtinTerminalSchemes[0].ID
	case "ohssh-dark":
		id = builtinTerminalSchemes[1].ID
	}
	for _, scheme := range builtinTerminalSchemes {
		if id == scheme.ID && scheme.valid() {
			return localizedBuiltinScheme(scheme), true
		}
	}
	for _, scheme := range p.Custom {
		if id == scheme.ID && scheme.valid() {
			return scheme, true
		}
	}
	return terminalScheme{}, false
}

func localizedBuiltinScheme(scheme terminalScheme) terminalScheme {
	if scheme.nameKey != "" {
		scheme.Name = i18n.Text(scheme.nameKey)
		scheme.nameKey = ""
	}
	return scheme
}

func (p terminalAppearance) effectiveScheme(dark bool) terminal.Scheme {
	return p.scheme(dark).rendered(p.contrast())
}

func (p terminalAppearance) contrast() float64 {
	switch p.MinimumContrast {
	case 3, 4.5, 7:
		return p.MinimumContrast
	default:
		return 1
	}
}

func (s terminalScheme) valid() bool {
	if s.ID == "" || s.nameKey == "" && strings.TrimSpace(s.Name) == "" {
		return false
	}
	for _, value := range s.colors() {
		if _, ok := parseSchemeColor(*value); !ok {
			return false
		}
	}
	return true
}

func (s *terminalScheme) colors() []*string {
	values := []*string{&s.Background, &s.Foreground, &s.Cursor, &s.Selection}
	for i := range s.Palette {
		values = append(values, &s.Palette[i])
	}
	return values
}

func parseSchemeColor(value string) (theme.Color, bool) {
	if len(value) != 7 || value[0] != '#' {
		return theme.Color{}, false
	}
	color, err := theme.ParseHex(value)
	return color, err == nil
}

func (s terminalScheme) rendered(minimum float64) terminal.Scheme {
	bg := theme.Hex(s.Background)
	scheme := terminal.Scheme{
		Background: bg, Foreground: contrastColor(theme.Hex(s.Foreground), bg, minimum),
		Cursor: theme.Hex(s.Cursor), CursorText: bg, Selection: theme.Hex(s.Selection),
	}
	for i, color := range s.Palette {
		scheme.Palette[i] = contrastColor(theme.Hex(color), bg, minimum)
	}
	return scheme
}

func contrastColor(color, background theme.Color, threshold float64) theme.Color {
	if threshold <= 1 || theme.ContrastRatio(color, background) >= threshold {
		return color
	}
	target := theme.Hex("#ffffff")
	if black := theme.Hex("#000000"); theme.ContrastRatio(black, background) > theme.ContrastRatio(target, background) {
		target = black
	}
	if theme.ContrastRatio(target, background) <= threshold {
		return target
	}
	low, high := float64(0), float64(1)
	for range 12 {
		mid := (low + high) / 2
		if theme.ContrastRatio(theme.Mix(color, target, mid), background) >= threshold {
			high = mid
		} else {
			low = mid
		}
	}
	return theme.Mix(color, target, high)
}
