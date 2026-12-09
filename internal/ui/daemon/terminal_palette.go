package daemon

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	termui "github.com/tangoui/tango/ui/terminal"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func vtBaseColors(palette ipc.TerminalPalette) vt.Colors {
	decode := func(rgb uint32) vt.Color { return vt.RGBColor(byte(rgb>>16), byte(rgb>>8), byte(rgb)) }
	colors := vt.Colors{Foreground: decode(palette.Foreground), Background: decode(palette.Background), Cursor: decode(palette.Cursor)}
	for i, rgb := range palette.ANSI {
		colors.Palette[i] = decode(rgb)
	}
	for i := 16; i < len(colors.Palette); i++ {
		color := termui.ResolveColor(vt.IndexedColor(uint8(i)), &termui.SchemeDark, true)
		colors.Palette[i] = vt.RGBColor(color.R, color.G, color.B)
	}
	return colors
}

func setTerminalPalette(t *terminal, palette *ipc.TerminalPalette) {
	if palette == nil || !palette.Valid() {
		return
	}
	t.mu.Lock()
	t.emulator.SetBaseColors(vtBaseColors(*palette))
	t.mu.Unlock()
}

func terminalColorEnv(palette *ipc.TerminalPalette) string {
	if palette == nil || !palette.Valid() {
		return ""
	}
	channel := func(value byte) float64 {
		c := float64(value) / 255
		if c <= .04045 {
			return c / 12.92
		}
		return math.Pow((c+.055)/1.055, 2.4)
	}
	bg := palette.Background
	if .2126*channel(byte(bg>>16))+.7152*channel(byte(bg>>8))+.0722*channel(byte(bg)) >= .179 {
		return "0;15"
	}
	return "15;0"
}

func withTerminalColorEnv(env []string, palette *ipc.TerminalPalette) []string {
	value := terminalColorEnv(palette)
	if value == "" {
		return env
	}
	return append(slices.DeleteFunc(env, func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "COLORFGBG")
	}), "COLORFGBG="+value)
}

func (d *Daemon) updateTerminalPalette(request ipc.Control) ipc.Result {
	if request.TerminalPalette == nil || !request.TerminalPalette.Valid() || len(request.IDs) > 256 {
		return fail(ipc.ErrProtocol)
	}
	d.mu.Lock()
	terms := make([]*terminal, 0, len(request.IDs))
	for _, id := range request.IDs {
		if term := d.terminals[id]; term != nil {
			terms = append(terms, term)
		}
	}
	d.mu.Unlock()
	var updateError error
	var legacy []string
	for _, term := range terms {
		if term.host != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			err := term.host.client.Call(ctx, ipc.Control{Op: "hostTerminalPalette", TerminalPalette: request.TerminalPalette}, nil)
			cancel()
			// Old hosts reject this valid operation with the generic protocol error.
			if err != nil && err.Error() == ipc.ErrProtocol.Error() {
				legacy = append(legacy, term.paneID)
				continue
			}
			updateError = errors.Join(updateError, err)
		}
		setTerminalPalette(term, request.TerminalPalette)
	}
	result := fail(updateError)
	result.LegacyPalettePanes = legacy
	return result
}
