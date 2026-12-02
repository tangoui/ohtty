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

func TestACPTerminalTakeoverComposer(t *testing.T) {
	for _, tc := range []struct {
		name, provider, screen, command string
		want                            bool
	}{
		{"OpenCode placeholder", "opencode", "┃\r\n┃  Ask anything… \"Fix a TODO\"\r\n┃  Build · Big Pickle OpenCode\r\nctrl+p commands\x1b[2;4H", "", true},
		{"OpenCode command", "opencode", "┃\r\n┃  /exit\r\n┃  Build · Big Pickle OpenCode\r\nctrl+p commands\x1b[2;9H", "/exit", true},
		{"OpenCode multiline draft", "opencode", "┃\r\n┃  Ask anything…\r\n┃  draft\r\n┃  Build · Big Pickle OpenCode\r\nctrl+p commands\x1b[2;4H", "", false},
		{"Qwen placeholder", "qwen-code", "────────\r\n>   Type your message or @path/to/file\r\n────────\x1b[2;3H", "", true},
		{"Qwen command", "qwen-code", "────────\r\n> /quit\r\n────────\x1b[2;8H", "/quit", true},
		{"Qwen approval", "qwen-code", "Enter to select, ↑↓ to navigate, Esc to go back\r\n────────\r\n>   Type your message or @path/to/file\r\n────────\x1b[3;3H", "", false},
		{"Qwen draft after cursor", "qwen-code", "────────\r\n> /quitstuff\r\n────────\x1b[2;8H", "/quit", false},
		{"Kimi blank", "kimi", "── input ────────\r\n \x1b[2;2H", "", true},
		{"Kimi command", "kimi", "── input ────────\r\n /exit", "/exit", true},
		{"Kimi shell mode", "kimi", "── shell ────────\r\n \x1b[2;2H", "", false},
		{"Copilot blank", "copilot", "────────\r\n❯ \r\n────────\r\n  ← open sidebar · Interactive · Manual Approval · / commands · ? help\x1b[2;3H", "", true},
		{"Copilot command", "copilot", "────────\r\n❯ /exit\r\n────────\r\n  ← open sidebar · Interactive · Manual Approval · / commands · ? help\x1b[2;8H", "/exit", true},
		{"Copilot trust dialog", "copilot", "Confirm folder trust\r\n❯ 1. Yes\r\n↑/↓ to navigate · enter to select · esc to cancel", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := &terminal{emulator: vt.New(vt.Options{Cols: 120, Rows: 10})}
			term.emulator.Write([]byte(tc.screen))
			if got := term.takeoverPromptLocked(model.CommandKind(tc.provider), tc.command); got != tc.want {
				t.Fatalf("takeover prompt accepted = %t, want %t", got, tc.want)
			}
		})
	}
}
