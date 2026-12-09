package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func openConversationTranscript(conversation model.Conversation) (*os.File, error) {
	key := conversation.Key
	if (key.AgentID != "claude" && key.AgentID != "codex") || !agent.ValidSessionID(key.AgentID, key.NativeID) {
		return nil, os.ErrNotExist
	}
	profile, err := chatIdentity(key.AgentID)
	if err != nil || profile != key.ProfileID {
		return nil, i18n.NewError("backend.originalCLILoginMismatch")
	}
	root, err := chatProviderRoot(key.AgentID)
	if err != nil {
		return nil, err
	}
	if key.AgentID == "claude" {
		return claude.OpenHistory(root, conversation.CWD, key.NativeID)
	}
	return openCodexRollout(root, key.NativeID)
}

func openCodexRollout(root, id string) (*os.File, error) {
	name, err := findCodexRollout(context.Background(), root, id)
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.Open(name)
}

func findCodexRollout(ctx context.Context, root, id string) (string, error) {
	var found string
	for _, folder := range []string{"sessions", "archived_sessions"} {
		err := filepath.WalkDir(filepath.Join(root, folder), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), "rollout-") &&
				strings.HasSuffix(entry.Name(), "-"+id+".jsonl") {
				found = path
				return fs.SkipAll
			}
			return nil
		})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if found != "" {
			return filepath.Rel(root, found)
		}
	}
	return "", os.ErrNotExist
}

type codexTranscriptRecord struct {
	Type    string
	Payload struct {
		ID, Type, Role, Name, Phase string
		CallID                      string `json:"call_id"`
		Arguments, Input, Output    json.RawMessage
		Content                     []struct{ Type, Text string }
	}
}

func codexTranscriptEvents(row codexTranscriptRecord, line uint64, language i18n.Language) []agent.ChatEvent {
	record := row.Payload
	if row.Type != "response_item" {
		return nil
	}
	event := agent.ChatEvent{ID: fmt.Sprintf("codex-transcript:%d", line)}
	switch {
	case record.Type == "message" && (record.Role == "user" || record.Role == "assistant"):
		var body strings.Builder
		for _, block := range record.Content {
			if (block.Type == "input_text" || block.Type == "output_text") &&
				!strings.HasPrefix(block.Text, "# AGENTS.md instructions") &&
				!strings.HasPrefix(block.Text, "<environment_context>") {
				body.WriteString(block.Text)
			}
			if block.Type == "input_image" {
				body.WriteByte('\n')
				body.WriteString(i18n.T(language, "backend.transcriptImage"))
			}
		}
		if text := strings.TrimSpace(body.String()); text != "" {
			event.Kind, event.Role, event.Text = "message", record.Role, text
			return []agent.ChatEvent{event}
		}
	case record.Type == "function_call" || record.Type == "custom_tool_call":
		if record.Name != "" {
			arguments := record.Arguments
			if record.Type == "custom_tool_call" {
				arguments = record.Input
			}
			event.Kind, event.Item, event.Text = "tool", record.CallID, agent.ToolCallLabel(record.Name, arguments)
			return []agent.ChatEvent{event}
		}
	case record.Type == "function_call_output" || record.Type == "custom_tool_call_output":
		if record.CallID != "" {
			event.Kind, event.Item = "tool-result", record.CallID
			event.Detail, event.ExitCode = agent.ToolOutput(record.Output)
			return []agent.ChatEvent{event}
		}
	}
	return nil
}

// walkTranscript keeps partial records from a still-running CLI out of the page.
func walkTranscript(reader io.Reader, visit func([]byte, uint64) bool) error {
	stream := bufio.NewReaderSize(reader, 1<<20)
	for lineNo := uint64(1); ; lineNo++ {
		line, err := stream.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = stream.ReadSlice('\n')
			}
			if err == nil {
				continue
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if !visit(line, lineNo) {
			return nil
		}
	}
}

func readTerminalTranscript(conversation model.Conversation, after uint64, limit int, language i18n.Language) (store.ChatPage, error) {
	page := store.ChatPage{Cursor: after}
	file, err := openConversationTranscript(conversation)
	if errors.Is(err, os.ErrNotExist) {
		return page, nil
	}
	if err != nil {
		return page, err
	}
	defer file.Close()
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 256)
	sequence, size := uint64(0), 0
	err = walkTranscript(file, func(line []byte, lineNo uint64) bool {
		var events []agent.ChatEvent
		if conversation.Key.AgentID == "claude" {
			events = claude.HistoryLine(line)
		} else {
			var row codexTranscriptRecord
			if json.Unmarshal(line, &row) == nil {
				events = codexTranscriptEvents(row, lineNo, language)
			}
		}
		for _, event := range events {
			sequence++
			if sequence <= after {
				continue
			}
			if len(event.Text) > 64<<10 {
				event.Text = strings.ToValidUTF8(event.Text[:64<<10], "�") + "\n…"
			}
			if len(page.Events) >= limit || size+len(event.Text) > 192<<10 {
				page.More = true
				return false
			}
			event.Seq = sequence
			page.Events, page.Cursor = append(page.Events, event), sequence
			size += len(event.Text)
		}
		return true
	})
	return page, err
}
