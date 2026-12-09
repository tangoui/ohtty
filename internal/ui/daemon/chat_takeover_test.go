package daemon

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func TestTerminalAuthenticationScreens(t *testing.T) {
	for _, tc := range []struct {
		provider agent.ID
		screen   string
		want     bool
	}{
		{"qwen-code", "\x1b[?25l│ Connect a Provider │\r\n│ › Qwen Account with Subscription New │\r\n│ QwenCloud │", true},
		{"qwen-code", "│ 连接服务商 │\r\n│ › Qwen 会员账号 │", true},
		{"qwen-code", "│ Waiting for sign-in… │\r\n│ c to copy link · Esc to cancel │", true},
		{"qwen-code", "│ Qwen OAuth Authentication │\r\n│ Waiting for authorization │", true},
		{"qwen-code", "We should document how to Connect a Provider\r\nWorking (esc to interrupt)", false},
		{"qwen-code", "Enter to select, ↑↓ to navigate, Esc to go back", false},
		{"claude", "Select login method:\r\n❯ 1. Claude account with subscription\r\n  2. Anthropic Console account", true},
		{"codex", "1. Sign in with ChatGPT\r\n2. Sign in with Device Code", true},
		{"kimi", "│ Welcome to Kimi Code CLI! │\r\n│ Model: not set, send /login to login │", true},
		{"opencode", "┃ Connect a provider · No provider selected", true},
		{"opencode", "Free models\r\nConnect a provider for access to more models", false},
		{"goose", "No provider configured. Run 'goose configure' first.", true},
	} {
		term := &terminal{emulator: vt.New(vt.Options{Cols: 100, Rows: 10})}
		term.emulator.Write([]byte(tc.screen))
		if got := term.authenticationScreenLocked(tc.provider); got != tc.want {
			t.Errorf("%s screen %q: got %t, want %t", tc.provider, tc.screen, got, tc.want)
		}
	}
}

func TestTakeoverSendsEnterOnlyForExactExitCommand(t *testing.T) {
	for _, tc := range []struct {
		name, screen, command string
		want                  bool
	}{
		{"idle", "› ", "", true},
		{"idle placeholder", "› \x1b[2mAsk Codex to do anything\x1b[0m\x1b[1;3H", "", true},
		{"draft after cursor", "› Ask Codex to do anything\x1b[1;3H", "", false},
		{"placeholder with slash command", "› /quit\x1b[2mAsk Codex\x1b[0m\x1b[1;8H", "/quit", false},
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
		{"Qwen OpenTUI placeholder", "qwen-code", "────────\r\n>   Type your message or @path/to/file\r\n────────\r\n  ➜ project · fixture\x1b[?25l", "", true},
		{"Qwen OpenTUI command", "qwen-code", "────────\r\n> /quit\r\n────────\r\n  ➜ project · fixture\x1b[?25l", "/quit", true},
		{"Qwen OpenTUI draft", "qwen-code", "────────\r\n> unsent draft\r\n────────\r\n  ➜ project · fixture\x1b[?25l", "", false},
		{"Qwen OpenTUI modal", "qwen-code", "Enter to select, ↑↓ to navigate, Esc to go back\r\n────────\r\n>   Type your message or @path/to/file\r\n────────\r\n  ➜ project · fixture\x1b[?25l", "", false},
		{"Qwen command", "qwen-code", "────────\r\n> /quit\r\n────────\x1b[2;8H", "/quit", true},
		{"Qwen approval", "qwen-code", "Enter to select, ↑↓ to navigate, Esc to go back\r\n────────\r\n>   Type your message or @path/to/file\r\n────────\x1b[3;3H", "", false},
		{"Qwen draft after cursor", "qwen-code", "────────\r\n> /quitstuff\r\n────────\x1b[2;8H", "/quit", false},
		{"Kimi blank", "kimi", "── input ────────\r\n \x1b[2;2H", "", true},
		{"Kimi command", "kimi", "── input ────────\r\n /exit", "/exit", true},
		{"Kimi shell mode", "kimi", "── shell ────────\r\n \x1b[2;2H", "", false},
		{"Copilot blank", "copilot", "────────\r\n❯ \r\n────────\r\n  ← open sidebar · Interactive · Manual Approval · / commands · ? help\x1b[2;3H", "", true},
		{"Copilot command", "copilot", "────────\r\n❯ /exit\r\n────────\r\n  ← open sidebar · Interactive · Manual Approval · / commands · ? help\x1b[2;8H", "/exit", true},
		{"Copilot trust dialog", "copilot", "Confirm folder trust\r\n❯ 1. Yes\r\n↑/↓ to navigate · enter to select · esc to cancel", "", false},
		{"Goose placeholder", "goose", "  ╌╌╌╌╌╌╌╌ 0% 0/128k\r\n> Enter to send · Ctrl+J newline\x1b[2;3H", "", true},
		{"Goose exit", "goose", "  ╌╌╌╌╌╌╌╌ 0% 0/128k\r\n> /exit", "/exit", true},
		{"Goose uses more than one input line", "goose", "  ╌╌╌╌╌╌╌╌ 0% 0/128k\r\n> /exit\r\n draft\x1b[2;8H", "/exit", false},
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
