package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/model"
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
	if !visible || y < 0 || y >= rows {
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
	case model.Claude:
		return slashComposer(before, after, "❯", command, "")
	case model.Codex:
		return slashComposer(before, after, "›", command, "")
	}
	return false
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

func (d *Daemon) releaseTerminalAgent(sessionID string, pane model.Pane, conversation model.Conversation) error {
	if !agent.TerminalChatTakeover(conversation.Key.AgentID) {
		return errors.New("请先正常退出终端里的 Agent，再重试切换")
	}
	provider := model.CommandKind(conversation.Key.AgentID)
	descriptor, _ := agent.Lookup(conversation.Key.AgentID)
	name, slash := descriptor.Name, "/exit"
	if provider == model.Codex || provider == "qwen-code" {
		slash = "/quit"
	}
	busy := errors.New("终端里的 " + name + " 正在工作或等待输入，等这一轮结束后再接管")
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
		return errors.New("源终端进程已变化，请重试")
	}
	term.mu.Lock()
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
			return errors.New("源终端进程已变化，请重试")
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
			return errors.New("还未确认 " + name + " 正常退出，请查看终端后重试")
		case <-ticker.C:
		}
	}
}
