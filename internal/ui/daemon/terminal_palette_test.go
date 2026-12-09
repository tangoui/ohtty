package daemon

import (
	"bytes"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func TestTerminalPaletteRepliesToColorQueries(t *testing.T) {
	var response []byte
	emulator := vt.New(vt.Options{Cols: 80, Rows: 24, Reply: func(reply []byte) {
		response = append(response, reply...)
	}})
	request := []byte("\x1b]10;?\a\x1b]11;?\a\x1b]12;?\a\x1b]4;1;?;255;?\a")
	emulator.Write(request)
	if !bytes.Contains(response, []byte("11;rgb:0000/0000/0000")) {
		t.Fatalf("expected the upstream default black reply, got %q", response)
	}
	response = nil
	emulator.SetBaseColors(vtBaseColors(ipc.TerminalPalette{Foreground: 0x27272a, Background: 0xfafafa, Cursor: 0x30303a, ANSI: [16]uint32{1: 0xc2410c}}))
	emulator.Write(request)
	for _, expected := range []string{"10;rgb:2727/2727/2a2a", "11;rgb:fafa/fafa/fafa", "12;rgb:3030/3030/3a3a", "4;1;rgb:c2c2/4141/0c0c", "4;255;rgb:eeee/eeee/eeee"} {
		if !bytes.Contains(response, []byte(expected)) {
			t.Errorf("reply %q misses %s", response, expected)
		}
	}
}
