package daemon

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/tangoui/tango/ui/terminal/vt"
)

const aiTextLimit = 96 << 10

type aiPosition struct {
	screen *vt.Screen
	row    uint64
	col    int
	layout uint64
}

func aiCursor(emulator *vt.Terminal) aiPosition {
	screen := emulator.Screen()
	col, row, _ := emulator.Cursor()
	return aiPosition{screen, screen.Evicted() + uint64(screen.ScrollbackLen()+row), col, emulator.LayoutVersion()}
}

type aiCommand struct {
	ID          uint64 `json:"id"`
	Line        string `json:"-"`
	ExitCode    int    `json:"exit_code"`
	HasExitCode bool   `json:"has_exit_code"`
	start, end  aiPosition
}

type aiTerminalState struct {
	idle           bool
	seq            uint64
	line           string
	running        *aiCommand
	recent         []aiCommand
	reserved       *aiCommand
	lastUserInput  time.Time
	userGeneration uint64
	userDirty      bool
	userSubmitted  bool
	userCommand    bool
}

func newAIEmulator(t *terminal) *vt.Terminal {
	return vt.New(t.vtOptions())
}

func (t *terminal) signalAIChangeLocked() {
	if t.aiChange != nil {
		close(t.aiChange)
		t.aiChange = nil
	}
}

func (t *terminal) watchAIChangeLocked() <-chan struct{} {
	if t.aiChange == nil {
		t.aiChange = make(chan struct{})
	}
	return t.aiChange
}

func (state *aiTerminalState) observe(emulator *vt.Terminal, event vt.Event) {
	switch event.Kind {
	case vt.EventCommandInput:
		state.idle = !state.userDirty
		state.reserved = nil
	case vt.EventCommandLine:
		state.line = event.CommandLine
	case vt.EventCommandStart:
		state.idle = false
		state.userCommand = state.userSubmitted
		state.userSubmitted = false
		if pending := state.reserved; pending != nil && state.line == pending.Line {
			state.running = pending
			state.running.start = aiCursor(emulator)
		} else {
			state.seq++
			state.running = &aiCommand{ID: state.seq, Line: state.line, start: aiCursor(emulator)}
		}
		state.reserved = nil
	case vt.EventCommandEnd:
		state.idle = false
		if state.userCommand {
			state.userDirty = false
			state.userCommand = false
		}
		state.line = ""
		if state.running == nil {
			return
		}
		cmd := *state.running
		cmd.ExitCode, cmd.HasExitCode, cmd.end = event.ExitCode, event.HasExitCode, aiCursor(emulator)
		state.running = nil
		if len(state.recent) == 64 {
			copy(state.recent, state.recent[1:])
			state.recent = state.recent[:63]
		}
		state.recent = append(state.recent, cmd)
	}
}

func (state *aiTerminalState) userInput(data []byte) {
	state.idle = false
	state.lastUserInput = time.Now()
	state.userGeneration++
	state.userDirty = true
	state.userCommand = false
	state.userSubmitted = len(data) != 0 && (data[len(data)-1] == '\r' || data[len(data)-1] == '\n')
	state.reserved = nil
}

const aiUserInputDelay = 3 * time.Second

func (t *terminal) enqueueAI(data []byte, command string) (uint64, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.enqueueAILocked(data, command)
}

func (t *terminal) enqueueAILocked(data []byte, command string) (uint64, string) {
	state := &t.aiTerminal
	if t.stopped || t.retired || t.takeover || t.emulator == nil {
		return 0, "not_found"
	}
	if time.Since(state.lastUserInput) < aiUserInputDelay || state.reserved != nil || command != "" && !state.idle {
		return 0, "terminal_busy"
	}
	select {
	case t.inputQueue <- data:
	default:
		return 0, "terminal_busy"
	}
	state.idle = false
	if command == "" {
		return 0, ""
	}
	state.seq++
	state.reserved = &aiCommand{ID: state.seq, Line: command}
	return state.seq, ""
}

func aiPrintable(text string) bool {
	return strings.IndexFunc(text, unicode.IsControl) == -1
}

var aiKeys = map[string]string{
	"enter": "\r", "tab": "\t", "escape": "\x1b", "backspace": "\x7f",
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D",
	"ctrl+c": "\x03", "ctrl+d": "\x04", "ctrl+u": "\x15", "ctrl+l": "\x0c",
}

func aiKeyBytes(text string, keys []string) ([]byte, error) {
	if (text == "") == (len(keys) == 0) || len(text) > 16<<10 || len(keys) > 128 || !aiPrintable(text) {
		return nil, fmt.Errorf("provide printable text or up to 128 named keys")
	}
	if text != "" {
		return []byte(text), nil
	}
	var data []byte
	for _, key := range keys {
		sequence, ok := aiKeys[strings.ToLower(key)]
		if !ok {
			return nil, fmt.Errorf("unknown terminal key")
		}
		data = append(data, sequence...)
	}
	return data, nil
}

func (state *aiTerminalState) latest() aiCommand {
	if len(state.recent) == 0 {
		return aiCommand{}
	}
	return state.recent[len(state.recent)-1]
}

type aiTerminalOutput struct {
	Text      string `json:"text"`
	CommandID uint64 `json:"command_id,omitempty"`
	Truncated bool   `json:"truncated"`
}

func (t *terminal) aiRead(lines int, after string) (aiTerminalOutput, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.aiReadLocked(lines, after)
}

func (t *terminal) aiReadLocked(lines int, after string) (aiTerminalOutput, error) {
	if t.emulator == nil {
		return aiTerminalOutput{}, fmt.Errorf("terminal is unavailable")
	}
	screen := t.emulator.Screen()
	cols, rows := screen.Size()
	oldest := screen.Evicted()
	last := oldest + uint64(screen.ScrollbackLen()+rows)
	first := oldest
	startCol, endCol := 0, cols
	var commandID uint64
	if after != "" {
		var cmd aiCommand
		for i := len(t.aiTerminal.recent) - 1; i >= 0; i-- {
			c := t.aiTerminal.recent[i]
			if after == strconv.FormatUint(c.ID, 10) || after == c.Line {
				cmd = c
				break
			}
		}
		layout := t.emulator.LayoutVersion()
		if cmd.ID == 0 || cmd.start.screen != screen || cmd.end.screen != screen || cmd.start.layout != layout ||
			cmd.end.layout != layout || cmd.start.row < oldest || cmd.end.row >= last || cmd.start.row > cmd.end.row {
			return aiTerminalOutput{}, fmt.Errorf("command output is outside the retained terminal buffer")
		}
		first, last, startCol, endCol, commandID = cmd.start.row, cmd.end.row+1, cmd.start.col, cmd.end.col, cmd.ID
	} else {
		for last > first {
			line := screen.BufferLine(int(last - oldest - 1))
			if aiRowText(line, 0, len(line.Cells)) != "" {
				break
			}
			last--
		}
	}
	truncated := last-first > uint64(lines)
	if truncated {
		first, startCol = last-uint64(lines), 0
	}
	text := make([]string, 0, last-first)
	size := 0
	for next := last; next > first; {
		next--
		line := screen.BufferLine(int(next - oldest))
		lo, hi := 0, len(line.Cells)
		if next == first {
			lo = min(hi, startCol)
		}
		if next == last-1 {
			hi = min(hi, endCol)
		}
		s := aiRowText(line, lo, hi)
		size += len(s) + 1
		if size > aiTextLimit {
			truncated = true
			break
		}
		text = append(text, s)
	}
	var result strings.Builder
	for i := len(text) - 1; i >= 0; i-- {
		if i != len(text)-1 {
			result.WriteByte('\n')
		}
		result.WriteString(text[i])
	}
	value := result.String()
	if after != "" {
		value = strings.TrimRight(value, "\n")
	}
	return aiTerminalOutput{Text: value, CommandID: commandID, Truncated: truncated}, nil
}

func aiRowText(line *vt.Line, lo, hi int) string {
	var text strings.Builder
	for i := lo; i < hi; i++ {
		cell := line.Cells[i]
		if cell.Rune != 0 {
			text.WriteRune(cell.Rune)
			for _, r := range line.Combining(i) {
				text.WriteRune(r)
			}
		} else if cell.Width != 0 {
			text.WriteByte(' ')
		}
	}
	return strings.TrimRight(text.String(), " ")
}
