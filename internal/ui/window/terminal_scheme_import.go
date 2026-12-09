package window

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tailscale/hujson"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui/theme"
	"howett.net/plist"
)

const maxTerminalSchemeBytes = 1 << 20

type importedScheme struct {
	name                                      string
	background, foreground, cursor, selection string
	ansi                                      [16]string
}

func readTerminalSchemes(path string) ([]terminalScheme, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxTerminalSchemeBytes {
		return nil, errors.New(i18n.Text("scheme.pickSmallFile"))
	}
	data, err := io.ReadAll(io.LimitReader(file, maxTerminalSchemeBytes+1))
	if err != nil {
		return nil, err
	}
	return parseTerminalSchemes(filepath.Base(path), data)
}

func parseTerminalSchemes(name string, data []byte) ([]terminalScheme, error) {
	if len(data) > maxTerminalSchemeBytes {
		return nil, errors.New(i18n.Text("scheme.fileTooLarge"))
	}
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	title := strings.TrimSuffix(name, filepath.Ext(name))
	var candidates []importedScheme
	var err error
	switch {
	case strings.EqualFold(filepath.Ext(name), ".itermcolors"), bytes.HasPrefix(data, []byte("bplist00")), bytes.HasPrefix(data, []byte("<")):
		candidates, err = parseITermScheme(title, data)
	case strings.EqualFold(filepath.Ext(name), ".json"), bytes.HasPrefix(data, []byte("{")), bytes.HasPrefix(data, []byte("[")):
		candidates, err = parseWindowsTerminalSchemes(data)
	default:
		candidates, err = parseGhosttyScheme(title, data)
	}
	if err != nil {
		return nil, i18n.WrapError(err, "scheme.readError", "error", err)
	}
	if len(candidates) == 0 || len(candidates) > 256 {
		return nil, errors.New(i18n.Text("scheme.themeCount"))
	}
	schemes := make([]terminalScheme, 0, len(candidates))
	for _, candidate := range candidates {
		scheme, err := candidate.normalized()
		if err != nil {
			return nil, i18n.WrapError(err, "scheme.namedImportError", "name", candidate.name, "error", err)
		}
		schemes = append(schemes, scheme)
	}
	return schemes, nil
}

func (candidate importedScheme) normalized() (terminalScheme, error) {
	bg, foreground := candidate.background, candidate.foreground
	if bg == "" || foreground == "" {
		return terminalScheme{}, errors.New(i18n.Text("scheme.missingColors"))
	}
	background, err := importedHex(bg)
	if err != nil {
		return terminalScheme{}, err
	}
	dark := darkSchemeBackground(theme.Hex(background))
	result := builtinTerminalSchemes[0]
	if dark {
		result = builtinTerminalSchemes[1]
	}
	result.nameKey = ""
	result.ID, result.Name, result.Dark = "custom-"+rand.Text(), strings.TrimSpace(candidate.name), dark
	if result.Name == "" {
		result.Name = i18n.Text("scheme.importDefault")
	}
	name := []rune(result.Name)
	result.Name = string(name[:min(len(name), 64)])
	fields := []string{background, foreground, candidate.cursor, candidate.selection}
	fields = append(fields, candidate.ansi[:]...)
	for i, out := range result.colors() {
		if fields[i] == "" {
			continue
		}
		encoded, err := importedHex(fields[i])
		if err != nil {
			return terminalScheme{}, err
		}
		*out = encoded
	}
	return result, nil
}

func importedHex(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "#") {
		value = "#" + value
	}
	if color, ok := parseSchemeColor(value); ok {
		return strings.ToLower(theme.HexString(color)), nil
	}
	return "", errors.New(i18n.Text("scheme.invalidRGB", "value", strconv.Quote(value)))
}

func darkSchemeBackground(bg theme.Color) bool {
	return theme.ContrastRatio(theme.Hex("#ffffff"), bg) > theme.ContrastRatio(theme.Hex("#000000"), bg)
}

func parseITermScheme(title string, data []byte) ([]importedScheme, error) {
	var entries map[string]map[string]any
	if _, err := plist.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	result := importedScheme{name: title}
	keys := []string{"Background Color", "Foreground Color", "Cursor Color", "Selection Color"}
	values := []*string{&result.background, &result.foreground, &result.cursor, &result.selection}
	for i := range result.ansi {
		keys = append(keys, fmt.Sprintf("Ansi %d Color", i))
		values = append(values, &result.ansi[i])
	}
	for i, key := range keys {
		entry, exists := entries[key]
		if !exists {
			continue
		}
		var channels [3]byte
		for i, component := range []string{"Red Component", "Green Component", "Blue Component"} {
			raw := entry[component]
			var value float64
			switch n := raw.(type) {
			case float64:
				value = n
			case uint64:
				value = float64(n)
			case int64:
				value = float64(n)
			default:
				return nil, errors.New(i18n.Text("scheme.missingComponent", "color", key, "component", component))
			}
			if math.IsNaN(value) || value < 0 || value > 1 {
				return nil, errors.New(i18n.Text("scheme.componentRange", "color", key, "component", component))
			}
			channels[i] = byte(math.Round(value * 255))
		}
		*values[i] = fmt.Sprintf("#%02x%02x%02x", channels[0], channels[1], channels[2])
	}
	return []importedScheme{result}, nil
}

func parseGhosttyScheme(title string, data []byte) ([]importedScheme, error) {
	result := importedScheme{name: title}
	fields := map[string]*string{
		"background": &result.background, "foreground": &result.foreground,
		"cursor-color": &result.cursor, "selection-background": &result.selection,
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key, value = strings.TrimSpace(key), strings.Trim(strings.TrimSpace(value), "\"'")
		if target := fields[key]; target != nil {
			if value == "" {
				return nil, errors.New(i18n.Text("scheme.missingColorValue", "key", key))
			}
			*target = value
		} else if key == "palette" {
			index, color, ok := strings.Cut(value, "=")
			n, err := strconv.Atoi(strings.TrimSpace(index))
			if !ok || err != nil || n < 0 || n > 255 || strings.TrimSpace(color) == "" {
				return nil, errors.New(i18n.Text("scheme.invalidGhosttyPalette"))
			}
			if _, err := importedHex(color); err != nil {
				return nil, err
			}
			if n < 16 {
				result.ansi[n] = color
			}
		}
	}
	return []importedScheme{result}, nil
}

func parseWindowsTerminalSchemes(data []byte) ([]importedScheme, error) {
	standard, err := hujson.Standardize(data)
	if err != nil {
		return nil, err
	}
	var values []map[string]string
	if bytes.HasPrefix(bytes.TrimSpace(standard), []byte("[")) {
		err = json.Unmarshal(standard, &values)
	} else {
		var wrapper struct{ Schemes []map[string]string }
		err = json.Unmarshal(standard, &wrapper)
		if err == nil && wrapper.Schemes != nil {
			values = wrapper.Schemes
		} else if err == nil {
			var single map[string]string
			err = json.Unmarshal(standard, &single)
			values = []map[string]string{single}
		}
	}
	if err != nil {
		return nil, err
	}
	keys := [...]string{"black", "red", "green", "yellow", "blue", "purple", "cyan", "white",
		"brightBlack", "brightRed", "brightGreen", "brightYellow", "brightBlue", "brightPurple", "brightCyan", "brightWhite"}
	schemes := make([]importedScheme, 0, len(values))
	for _, entry := range values {
		value := importedScheme{name: entry["name"], background: entry["background"], foreground: entry["foreground"],
			cursor: entry["cursorColor"], selection: entry["selectionBackground"]}
		for i, key := range keys {
			value.ansi[i] = entry[key]
		}
		schemes = append(schemes, value)
	}
	return schemes, nil
}
