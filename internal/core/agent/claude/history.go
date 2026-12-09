package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
)

var nativeIDPattern = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

func EncodedProject(project string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '-'
	}, filepath.Clean(project))
}

func OpenHistory(root, project, id string) (*os.File, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(project) || !nativeIDPattern.MatchString(id) {
		return nil, errors.New("invalid Claude history identity")
	}
	directory, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	file, err := directory.Open(filepath.Join("projects", EncodedProject(project), id+".jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		if canonical, resolveErr := filepath.EvalSymlinks(project); resolveErr == nil && canonical != project {
			file, err = directory.Open(filepath.Join("projects", EncodedProject(canonical), id+".jsonl"))
		}
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("invalid Claude transcript")
	}
	return file, nil
}

func savedHistory(root, project, id string) ([]agent.ChatEvent, error) {
	file, err := OpenHistory(root, project, id)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	const window = 8 << 20
	if info.Size() > window {
		if _, err = file.Seek(-window, io.SeekEnd); err != nil {
			return nil, err
		}
	}
	reader := bufio.NewReaderSize(file, 64<<10)
	if info.Size() > window {
		for {
			_, err = reader.ReadSlice('\n')
			if !errors.Is(err, bufio.ErrBufferFull) {
				break
			}
		}
	}
	events := make([]agent.ChatEvent, 0, 96)
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(line) > 1<<20 {
			continue
		}
		events = append(events, HistoryLine(line)...)
		if len(events) > 96 {
			events = events[len(events)-96:]
		}
	}
	return events, nil
}

func HistoryLine(line []byte) []agent.ChatEvent {
	var frame struct {
		Type, UUID  string
		IsSidechain bool
		Message     struct {
			Role    string
			Content json.RawMessage
		}
	}
	if json.Unmarshal(line, &frame) != nil || frame.IsSidechain || frame.UUID == "" ||
		(frame.Type != "user" && frame.Type != "assistant") || frame.Message.Role != frame.Type {
		return nil
	}
	var text string
	if json.Unmarshal(frame.Message.Content, &text) == nil && text != "" {
		return []agent.ChatEvent{{ID: "claude-history:" + frame.UUID, Kind: "history-message", Role: frame.Type, Text: historyText(text)}}
	}
	var blocks []struct {
		Type, Text, Name, ID string
		ToolUseID            string `json:"tool_use_id"`
		Input, Content       json.RawMessage
	}
	if json.Unmarshal(frame.Message.Content, &blocks) != nil {
		return nil
	}
	var result []agent.ChatEvent
	for index, block := range blocks {
		event := agent.ChatEvent{ID: fmt.Sprintf("claude-history:%s:%d", frame.UUID, index)}
		switch block.Type {
		case "text":
			event.Kind, event.Role, event.Text = "history-message", frame.Type, historyText(block.Text)
		case "tool_use":
			event.Kind, event.Item, event.Text = "history-tool", block.ID, agent.ToolCallLabel(block.Name, block.Input)
		case "tool_result":
			event.Kind, event.Item = "history-tool-result", block.ToolUseID
			event.Detail, event.ExitCode = agent.ToolOutput(block.Content)
		default:
			continue
		}
		result = append(result, event)
	}
	return result
}

func historyText(text string) string {
	if len(text) <= 64<<10 {
		return text
	}
	return string(bytes.ToValidUTF8([]byte(text[:64<<10]), []byte("�"))) + "\n…"
}
