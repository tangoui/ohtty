package daemon

import (
	"testing"

	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func TestTakeoverSendsEnterOnlyForExactExitCommand(t *testing.T) {
	for _, tc := range []struct {
		name, screen, command string
		want                  bool
	}{
		{"idle", "› ", "", true},
		{"working", "Working (esc to interrupt)\r\n› ", "", false},
		{"input before cursor", "› unfinished", "", false},
		{"confirmed slash command", "› /quit", "/quit", true},
		{"unsubmitted text after cursor", "› /quitunfinished\x1b[10D", "/quit", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := &terminal{emulator: vt.New(vt.Options{Cols: 80, Rows: 8})}
			term.emulator.Write([]byte(tc.screen))
			if got := term.takeoverPromptLocked(model.Codex, tc.command); got != tc.want {
				t.Fatalf("takeover prompt accepted = %t, want %t", got, tc.want)
			}
		})
	}
}
