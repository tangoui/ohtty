package daemon

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	tango "github.com/tangoui/tango/ui/terminal"
	"github.com/tangoui/tango/ui/terminal/vt"
	"github.com/tangoui/tango/ui/theme"
)

func TestRecoverySeparatorKeepsOnePhysicalRow(t *testing.T) {
	at := time.Date(2026, 12, 1, 13, 40, 0, 0, time.UTC)
	for _, cols := range []int{2, 8, 22, 80} {
		term := vt.New(vt.Options{Cols: cols, Rows: 12, Scrollback: 20})
		term.Write([]byte(recoverySeparator(cols, at)))
		rowsWithMarker := 0
		for row := range 12 {
			line := term.Screen().Line(row)
			if line.Size != vt.RowSingle {
				t.Fatalf("separator changed row size at %d columns", cols)
			}
			if line.Wrapped {
				t.Fatalf("separator wrapped at %d columns on row %d", cols, row)
			}
			for _, cell := range line.Cells {
				if cell.Rune == '↺' {
					rowsWithMarker++
					if term.Screen().Styles().Get(cell.Style).Attr != vt.AttrFaint {
						t.Errorf("separator at %d columns does not use dim text", cols)
					}
				}
			}
		}
		if rowsWithMarker != 1 {
			t.Errorf("at %d columns got %d recovery symbols", cols, rowsWithMarker)
		}
	}
	if result := recoverySeparator(22, at); strings.Contains(result, "12/01") {
		t.Errorf("separator at 22 columns included the date: %q", result)
	}
}

func TestRecoverySeparatorPreservesPromptsBelowOldCursor(t *testing.T) {
	emulator := vt.New(vt.Options{Cols: 80, Rows: 3, Scrollback: 20})
	emulator.Write([]byte("first prompt\r\nsecond prompt\r\nlast prompt\x1b[1;4H"))
	appendRecoverySeparator(emulator, time.Date(2026, 12, 1, 13, 40, 0, 0, time.UTC))
	emulator.Write([]byte("new prompt"))
	screen := emulator.Screen()
	for i, want := range []string{"first prompt", "second prompt", "last prompt", "─── ↺ 已恢复 12/01 13:40 ───", "new prompt"} {
		line := screen.BufferLine(i)
		if line == nil || recoveryTestLineText(line) != want {
			t.Fatalf("replay row %d did not retain %q", i, want)
		}
	}
}

func TestRestoreVTNormalizesLegacyRecoveryRows(t *testing.T) {
	const cols, rows = 80, 4
	options := vt.Options{Cols: cols, Rows: rows, Scrollback: 20}
	emulator := vt.New(options)
	emulator.Write([]byte("before\r\n\x1b#6─── ↺ 已恢复 12/01 13:40 ───\r\nafter\r\n\x1b#6legitimate DEC row\r\n\x1b#3↺ 已恢复 13:40\r\nprompt"))
	data, err := emulator.AppendState(nil, vt.StateOptions{MaxHistory: 20})
	if err != nil {
		t.Fatal(err)
	}
	restored := restoreVT(historyFrame{Grid: ipc.Grid{Cols: cols, Rows: rows}, Data: data}, options)
	if restored == nil {
		t.Fatal("failed to decode legacy replay")
	}
	for i, want := range []vt.RowSize{vt.RowSingle, vt.RowSingle, vt.RowSingle, vt.RowDoubleWidth, vt.RowSingle, vt.RowSingle} {
		old, got := emulator.Screen().BufferLine(i), restored.Screen().BufferLine(i)
		if got.Size != want || recoveryTestLineText(got) != recoveryTestLineText(old) {
			t.Errorf("row %d is size %d and text %q", i, got.Size, recoveryTestLineText(got))
		}
	}
}

func recoveryTestLineText(line *vt.Line) string {
	var text strings.Builder
	for _, cell := range line.Cells {
		if cell.Rune != 0 {
			text.WriteRune(cell.Rune)
		}
	}
	return text.String()
}

type recoveryPaintConn struct{ *io.PipeReader }

func (recoveryPaintConn) Resize(_, _, _, _ int) error { return nil }
func (recoveryPaintConn) Write(b []byte) (int, error) { return len(b), nil }

func TestRecoverySeparatorPaintsOneNormalLine(t *testing.T) {
	const fontSize, lineHeight = 15, 18
	for _, dark := range []bool{false, true} {
		style := theme.Shadcn()
		palette := tango.SchemeLight
		if dark {
			style, palette = theme.Shadcn(theme.Dark()), tango.SchemeDark
		}
		reader, writer := io.Pipe()
		terminal := tango.New(tango.Options{Conn: recoveryPaintConn{reader}})
		t.Cleanup(func() { terminal.Close(); writer.Close() })
		driver := ui.NewDriver(func(c *ui.Context) {
			tango.View(c, terminal).Layout(layout.Fill()).FontSize(fontSize).Scheme(palette)
		}, ui.DriverOptions{Width: 640, Height: 108, Theme: style})
		driver.Settle()
		render := func(writeLine func(*vt.Terminal)) ([]byte, int) {
			emulator := terminal.Lock()
			emulator.Write([]byte("\x1bc\x1b[?25lbefore gyp$"))
			writeLine(emulator)
			emulator.Write([]byte("after gyp$"))
			terminal.Unlock()
			frame := driver.Frame()
			return bytes.Clone(frame.Pix), frame.Stride * lineHeight
		}
		blank, rowBytes := render(func(v *vt.Terminal) { v.Write([]byte("\r\n\r\n")) })
		regular, _ := render(func(v *vt.Terminal) {
			v.Write([]byte("\r\n\x1b[2m─── ↺ 已恢复 12/01 13:40 ───\x1b[22m\r\n"))
		})
		separator, _ := render(func(v *vt.Terminal) {
			appendRecoverySeparator(v, time.Date(2026, 12, 1, 13, 40, 0, 0, time.UTC))
			v.Write([]byte("\x1b[?25l")) // recovery shows the cursor; keep it out of the comparison
		})
		if !bytes.Equal(separator, regular) || bytes.Equal(separator[rowBytes:2*rowBytes], blank[rowBytes:2*rowBytes]) {
			t.Errorf("dark=%t: recovery separator does not match ordinary-size dimmed glyphs", dark)
		}
		for _, rowMode := range []string{"\x1b#3", "\x1b#4"} {
			double, _ := render(func(v *vt.Terminal) {
				v.Write([]byte("\r\n" + rowMode + "gypQW\r\n"))
			})
			if bytes.Equal(double[rowBytes:2*rowBytes], blank[rowBytes:2*rowBytes]) {
				t.Errorf("dark=%t: unpaired DEC row %q had no visible glyphs", dark, rowMode)
			}
			if !bytes.Equal(double[:rowBytes], blank[:rowBytes]) || !bytes.Equal(double[2*rowBytes:], blank[2*rowBytes:]) {
				t.Errorf("dark=%t: Tango drew unpaired DEC row %q outside its row", dark, rowMode)
			}
		}
	}
}

// A program that was running before an OS restart can leave input modes
// on (Claude Code: any-event mouse in SGR format, kitty keys). The restored
// pane runs a new shell that never asked for them, so the separator turns
// them off; otherwise mouse motion reaches the shell as "35;11;1M…".
func TestRecoverySeparatorResetsInputModes(t *testing.T) {
	emulator := vt.New(vt.Options{Cols: 80, Rows: 6, Scrollback: 20})
	emulator.Write([]byte("\x1b[?1003h\x1b[?1006h\x1b[?1004h\x1b[?1h\x1b=\x1b[?2004h\x1b[?1007h\x1b[?25l" +
		"\x1b[>4;2m\x1b[>1u\x1b[>3u\x1b[?2026h\x1b[?67h\x1b[?8l\x1b[20h\x1b[?5h"))
	before := emulator.Modes()
	if before.MouseTracking == vt.MouseTrackingOff || before.KittyKeys == 0 || before.ModifyOtherKeys == 0 {
		t.Fatalf("setup did not enable the modes: %+v", before)
	}
	appendRecoverySeparator(emulator, time.Date(2026, 12, 7, 18, 49, 0, 0, time.UTC))
	got := emulator.Modes()
	want := vt.New(vt.Options{Cols: 80, Rows: 6}).Modes()
	if got != want {
		t.Fatalf("modes after recovery = %+v, want %+v", got, want)
	}
	// A later kitty push by the new program must start from an empty stack.
	emulator.Write([]byte("\x1b[<u"))
	if emulator.Modes().KittyKeys != 0 {
		t.Fatalf("kitty stack survived recovery: %v", emulator.Modes().KittyKeys)
	}
	// The reset is part of the replay a window receives.
	state, err := emulator.AppendState(nil, vt.StateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	view := restoreVT(historyFrame{Grid: ipc.Grid{Cols: 80, Rows: 6}, Data: state}, vt.Options{Scrollback: 20})
	if view == nil {
		t.Fatal("failed to decode the replay")
	}
	if view.Modes() != want {
		t.Fatalf("replayed modes = %+v, want %+v", view.Modes(), want)
	}
}

// The alternate screen keeps its own kitty stack.
func TestRecoverySeparatorResetsAlternateScreenKittyKeys(t *testing.T) {
	emulator := vt.New(vt.Options{Cols: 80, Rows: 6, Scrollback: 20})
	emulator.Write([]byte("\x1b[?1049h\x1b[>1u\x1b[?1003h"))
	appendRecoverySeparator(emulator, time.Now())
	emulator.Write([]byte("\x1b[?1049h"))
	if m := emulator.Modes(); m.KittyKeys != 0 || m.MouseTracking != vt.MouseTrackingOff {
		t.Fatalf("alternate screen modes after recovery = %+v", m)
	}
}
