package daemon

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/acp"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui/terminal/vt"
)

type terminalComposerState uint8

const (
	terminalComposerUnknown terminalComposerState = iota
	terminalComposerIdle
	terminalComposerBusy
)

func transcriptComposerState(conversation model.Conversation) terminalComposerState {
	file, err := openConversationTranscript(conversation)
	if err != nil {
		return terminalComposerUnknown
	}
	defer file.Close()
	state := terminalComposerUnknown
	if err = walkTranscript(file, func(line []byte, _ uint64) bool {
		var row struct {
			Type                string
			IsSidechain, IsMeta bool
			Payload             struct{ Type string }
			Message             struct {
				StopReason string `json:"stop_reason"`
			}
		}
		if json.Unmarshal(line, &row) != nil || row.IsSidechain || row.IsMeta {
			return true
		}
		if conversation.Key.AgentID == "codex" && row.Type == "event_msg" {
			switch row.Payload.Type {
			case "task_started", "turn_started":
				state = terminalComposerBusy
			case "task_complete", "turn_complete", "turn_aborted":
				state = terminalComposerIdle
			}
		} else if conversation.Key.AgentID == "claude" {
			switch {
			case row.Type == "assistant" && (row.Message.StopReason == "end_turn" || row.Message.StopReason == "stop_sequence"):
				state = terminalComposerIdle
			case row.Type == "user" || row.Type == "assistant":
				state = terminalComposerBusy
			}
		}
		return true
	}); err != nil {
		return terminalComposerUnknown
	}
	return state
}

func (t *terminal) takeoverPromptLocked(provider model.CommandKind, command string) bool {
	if t.stopped || t.retired || t.emulator == nil {
		return false
	}
	x, y, visible := t.emulator.Cursor()
	screen := t.emulator.Screen()
	_, rows := screen.Size()
	// The normal composer has a visible caret immediately after the
	// prompt (or after the exact slash command that we just entered).
	if !visible && provider != "qwen-code" {
		return false
	}
	lines := make([]string, rows)
	for index := 0; index < rows; index++ {
		lines[index] = strings.TrimSpace(takeoverText(screen.Line(index).Cells))
	}
	visibleText := strings.Join(lines, "\n")
	lower := strings.ToLower(visibleText)
	if strings.Contains(lower, "esc to interrupt") || strings.Contains(lower, "esc to cancel") ||
		strings.Contains(lower, "esc to go back") || strings.Contains(lower, "esc interrupt") ||
		approvalScreen(visibleText, nil) || claudeScreenReason(visibleText) != "" {
		return false
	}
	if provider == "qwen-code" && !visible {
		return qwenOpenTUIComposer(lines, command)
	}
	if y < 0 || y >= rows {
		return false
	}
	cells := screen.Line(y).Cells
	x = max(0, min(x, len(cells)))
	before := strings.TrimSpace(takeoverText(cells[:x]))
	after := strings.TrimSpace(takeoverText(cells[x:]))
	switch provider {
	case "opencode":
		if !strings.Contains(lower, "ctrl+p commands") || y < 1 || lines[y-1] != "┃" {
			return false
		}
		for _, line := range lines[y+1 : min(rows, y+5)] {
			content, ok := strings.CutPrefix(line, "┃")
			if !ok {
				return false
			}
			if content = strings.TrimSpace(content); content != "" {
				return strings.Contains(content, " · ") && slashComposer(before, after, "┃", command, "Ask anything")
			}
		}
		return false
	case "qwen-code":
		return borderedTakeoverLine(lines, y) && slashComposer(before, after, ">", command, "Type your message")
	case "kimi":
		if y < 1 || !strings.HasPrefix(lines[y-1], "── input ─") || before != command || after != "" {
			return false
		}
		for _, line := range lines[y+1:] {
			if takeoverDivider(line) {
				break
			}
			if line != "" {
				return false
			}
		}
		return true
	case "copilot":
		return borderedTakeoverLine(lines, y) && strings.Contains(lower, "/ commands") &&
			strings.Contains(lower, "? help") && slashComposer(before, after, "❯", command, "")
	case "goose":
		return y > 0 && len(strings.TrimSpace(strings.Join(lines[y+1:], ""))) == 0 &&
			strings.HasPrefix(lines[y-1], "╌╌╌╌") && slashComposer(before, after, ">", command, "Enter to send · Ctrl+J newline")
	case model.Claude:
		return slashComposer(before, after, "❯", command, "")
	case model.Codex:
		// An empty Codex composer shows a faint, rotating hint after the
		// caret ("Ask Codex to do anything", …). Typed drafts are not faint.
		if command == "" && after != "" && faintCells(screen, cells[x:]) {
			after = ""
		}
		return slashComposer(before, after, "›", command, "")
	}
	return false
}

// faintCells reports whether every visible character in cells is drawn faint.
func faintCells(screen *vt.Screen, cells []vt.Cell) bool {
	for _, cell := range cells {
		if cell.Rune != 0 && cell.Rune != ' ' && screen.Styles().Get(cell.Style).Attr&vt.AttrFaint == 0 {
			return false
		}
	}
	return true
}

func takeoverText(cells []vt.Cell) string {
	var text strings.Builder
	for _, cell := range cells {
		if cell.Rune == 0 {
			if cell.Width > 0 {
				text.WriteByte(' ')
			}
		} else {
			text.WriteRune(cell.Rune)
		}
	}
	return text.String()
}

func (t *terminal) authenticationScreenLocked(provider agent.ID) bool {
	if t.stopped || t.retired || t.emulator == nil {
		return false
	}
	screen := t.emulator.Screen()
	_, rows := screen.Size()
	lines := make([]string, rows)
	for i := range lines {
		lines[i] = strings.Trim(takeoverText(screen.Line(i).Cells), " │┃║")
	}
	text := strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
	all := func(markers ...string) bool {
		for _, marker := range markers {
			if !strings.Contains(text, marker) {
				return false
			}
		}
		return true
	}
	switch provider {
	case "qwen-code":
		for _, line := range lines {
			switch line {
			case "Connect a Provider":
				return all("Qwen Account with Subscription") || all("Terms of Services and Privacy Notice")
			case "连接服务商":
				return all("Qwen 会员账号") || all("服务条款和隐私声明")
			case "連接服務商":
				return all("使用 Qwen 訂閱帳號") || all("服務條款和隱私聲明")
			case "Waiting for sign-in…", "正在等待登录…", "正在等待登入…":
				return all("chat.qwen.ai") || all("Esc to cancel") || all("按 Esc 取消")
			case "Qwen OAuth Authentication", "Qwen OAuth 认证", "Qwen OAuth 認證":
				return all("Waiting for authorization") || all("等待授权中") || all("等待授權中")
			}
		}
	case "claude":
		return all("Select login method:", "Claude account with subscription", "Anthropic Console account")
	case "codex":
		return all("Sign in with ChatGPT", "Sign in with Device Code")
	case "kimi":
		return all("Welcome to Kimi Code CLI!", "Model: not set, send /login to login")
	case "opencode":
		return all("Connect a provider", "No provider selected")
	case "goose":
		return all("No provider configured. Run 'goose configure' first.")
	}
	return false
}

func (d *Daemon) terminalAuthenticationScreen(sessionID string, pane model.Pane, key model.ConversationKey) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	term := d.terminals[pane.ID]
	current := d.state.Session(sessionID).Pane(pane.ID)
	if term == nil || term.ssh || !sameHandoffSource(current, pane, key) || terminalWriterReleased(*current) {
		return false
	}
	term.mu.Lock()
	defer term.mu.Unlock()
	return term.authenticationScreenLocked(key.AgentID)
}

func slashComposer(before, after, prompt, command, placeholder string) bool {
	value, hasPrompt := strings.CutPrefix(before, prompt)
	return hasPrompt && strings.TrimSpace(value) == command &&
		(after == "" || command == "" && placeholder != "" && strings.HasPrefix(after, placeholder))
}

func takeoverDivider(text string) bool {
	return strings.HasPrefix(text, "────") && strings.Trim(text, "─") == ""
}

func borderedTakeoverLine(lines []string, y int) bool {
	return y > 0 && y+1 < len(lines) && takeoverDivider(lines[y-1]) && takeoverDivider(lines[y+1])
}

// OpenTUI draws its own caret. Use the bordered editor above Qwen's
// directory/model footer to identify the focused prompt.
func qwenOpenTUIComposer(lines []string, command string) bool {
	for index := len(lines) - 1; index >= 3; index-- {
		if !strings.HasPrefix(lines[index], "➜ ") || !strings.Contains(lines[index], " · ") {
			continue
		}
		y := index - 2
		value, ok := strings.CutPrefix(lines[y], ">")
		if !ok || !borderedTakeoverLine(lines, y) {
			return false
		}
		value = strings.TrimSpace(value)
		if command != "" {
			return value == command
		}
		return value == "Type your message or @path/to/file"
	}
	return false
}

func (d *Daemon) releaseTerminalAgent(sessionID string, pane model.Pane, conversation model.Conversation) error {
	if !agent.TerminalChatTakeover(conversation.Key.AgentID) {
		return i18n.NewError("backend.exitAgentBeforeSwitch")
	}
	provider := model.CommandKind(conversation.Key.AgentID)
	descriptor, _ := agent.Lookup(conversation.Key.AgentID)
	name, slash := descriptor.Name, "/exit"
	if provider == model.Codex || provider == "qwen-code" {
		slash = "/quit"
	}
	busy := i18n.NewError("backend.terminalAgentBusy", "name", name)
	if transcriptComposerState(conversation) == terminalComposerBusy {
		return busy
	}
	d.mu.Lock()
	term := d.terminals[pane.ID]
	current := d.state.Session(sessionID).Pane(pane.ID)
	if term == nil || term.ssh || !sameHandoffSource(current, pane, conversation.Key) ||
		d.state.Conversations[conversation.ID].Owner != conversation.Owner ||
		pane.Command.Kind == model.Shell && agent.SessionProvider(agent.ID(commandAgent(pane.Foreground))) != conversation.Key.AgentID {
		d.mu.Unlock()
		return i18n.NewError("backend.sourceProcessChanged")
	}
	term.mu.Lock()
	if term.authenticationScreenLocked(conversation.Key.AgentID) {
		term.mu.Unlock()
		d.mu.Unlock()
		return acp.ErrAuthenticationRequired
	}
	attention := d.state.Attention.Latest[pane.ID]
	if term.takeover || !term.takeoverPromptLocked(provider, "") || len(term.inputQueue) != 0 ||
		attention.Reason == model.Approval || attention.Reason == model.Answer || attention.Reason == model.Inferred {
		term.mu.Unlock()
		d.mu.Unlock()
		return busy
	}
	term.takeover = true
	term.inputQueue <- []byte(slash)
	term.mu.Unlock()
	d.mu.Unlock()
	defer func() {
		term.mu.Lock()
		term.takeover = false
		term.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	submitted := false
	for {
		d.mu.Lock()
		current := d.state.Session(sessionID).Pane(pane.ID)
		if current == nil || d.terminals[pane.ID] != term || current.AgentStartedAt != pane.AgentStartedAt ||
			current.ConversationID != pane.ConversationID || d.state.Conversations[conversation.ID].Owner != conversation.Owner {
			d.mu.Unlock()
			return i18n.NewError("backend.sourceProcessChanged")
		}
		if terminalWriterReleased(*current) {
			d.mu.Unlock()
			return nil
		}
		if !submitted {
			term.mu.Lock()
			if term.takeoverPromptLocked(provider, slash) && len(term.inputQueue) == 0 {
				term.inputQueue <- []byte("\r")
				submitted = true
			}
			term.mu.Unlock()
		}
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return i18n.NewError("backend.agentExitUnconfirmed", "name", name)
		case <-ticker.C:
		}
	}
}
