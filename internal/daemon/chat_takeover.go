package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/model"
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
	prompt := "›"
	if provider == model.Claude {
		prompt = "❯"
	}
	// The normal composer has a visible caret immediately after the
	// prompt (or after the exact slash command that we just entered).
	var visibleText strings.Builder
	for index := 0; index < rows; index++ {
		var line strings.Builder
		for _, cell := range screen.Line(index).Cells {
			if cell.Rune == 0 {
				if cell.Width > 0 {
					line.WriteByte(' ')
				}
			} else {
				line.WriteRune(cell.Rune)
			}
		}
		visibleText.WriteString(strings.TrimSpace(line.String()) + "\n")
	}
	lower := strings.ToLower(visibleText.String())
	if strings.Contains(lower, "esc to interrupt") || strings.Contains(lower, "esc to cancel") ||
		approvalScreen(visibleText.String(), nil) || claudeScreenReason(visibleText.String()) != "" {
		return false
	}
	if !visible || y < 0 || y >= rows {
		return false
	}
	cells := screen.Line(y).Cells
	x = min(x, len(cells))
	for _, cell := range cells[x:] {
		if cell.Rune != 0 && cell.Rune != ' ' {
			return false
		}
	}
	var before strings.Builder
	for _, cell := range cells[:x] {
		if cell.Rune == 0 {
			if cell.Width > 0 {
				before.WriteByte(' ')
			}
		} else {
			before.WriteRune(cell.Rune)
		}
	}
	value := strings.TrimSpace(before.String())
	return strings.HasPrefix(value, prompt) && strings.TrimSpace(strings.TrimPrefix(value, prompt)) == command
}

func (d *Daemon) releaseTerminalAgent(sessionID string, pane model.Pane, conversation model.Conversation) error {
	if !agent.TerminalChatTakeover(conversation.Key.AgentID) {
		return errors.New("请先正常退出终端里的 Agent，再重试切换")
	}
	provider := model.CommandKind(conversation.Key.AgentID)
	name, slash := "Codex", "/quit"
	if provider == model.Claude {
		name, slash = "Claude Code", "/exit"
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
		pane.Command.Kind == model.Shell && pane.Foreground != string(provider) {
		d.mu.Unlock()
		return errors.New("源终端进程已变化，请重试")
	}
	term.mu.Lock()
	if term.takeover || !term.takeoverPromptLocked(provider, "") || len(term.inputQueue) != 0 {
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
