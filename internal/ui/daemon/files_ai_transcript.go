package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

type filesAITranscriptSpan struct {
	Key              model.ConversationKey
	From, Through    int64
	Start, End       time.Time
	TurnID, CWD      string
	RequireTimestamp bool
}

func openFilesAITranscript(ctx context.Context, key model.ConversationKey, launchCWD string, cursor store.FilesAICursor) (*os.File, store.FilesAICursor, error) {
	profile, err := chatIdentity(key.AgentID)
	if err != nil || key.ProfileID != profile || !agent.ValidSessionID(key.AgentID, key.NativeID) {
		return nil, cursor, os.ErrNotExist
	}
	root, err := chatProviderRoot(key.AgentID)
	if err != nil {
		return nil, cursor, err
	}
	var file *os.File
	switch key.AgentID {
	case "claude":
		file, err = claude.OpenHistory(root, launchCWD, key.NativeID)
	case "codex":
		if cursor.Name == "" {
			cursor.Name, err = findCodexRollout(ctx, root, key.NativeID)
		}
		if err == nil && (!filepath.IsLocal(cursor.Name) || !strings.HasSuffix(cursor.Name, "-"+key.NativeID+".jsonl")) {
			err = os.ErrNotExist
		}
		if err == nil {
			var dir *os.Root
			dir, err = os.OpenRoot(root)
			if err == nil {
				defer dir.Close()
				file, err = dir.Open(cursor.Name)
			}
		}
	default:
		err = os.ErrNotExist
	}
	if err != nil {
		return nil, cursor, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, cursor, os.ErrNotExist
	}
	id := workspaceFileIdentity(file, info)
	if id == "" || cursor.FileID != "" && cursor.FileID != id || cursor.Offset < 0 || cursor.Offset > info.Size() {
		file.Close()
		return nil, cursor, errors.New("transcript changed")
	}
	cursor.FileID = id
	return file, cursor, nil
}

type filesAITranscriptRecord struct {
	Type, CWD, SessionID, Timestamp string
	IsSidechain                     bool
	Message                         struct {
		Content json.RawMessage
	}
	Payload struct {
		Type, Name, ID, CWD string
		TurnID              string `json:"turn_id"`
		Input, Arguments    json.RawMessage
	}
}

func readFilesAIPaths(ctx context.Context, file io.ReaderAt, span filesAITranscriptSpan) ([]string, int64, bool, error) {
	if span.From < 0 || span.Through < span.From {
		return nil, span.From, false, errors.New("invalid transcript range")
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(file, span.From, span.Through-span.From), 32<<10)
	next, usable := span.From, true
	var paths []string
	cwd, turn := span.CWD, ""
	for next < span.Through {
		if err := ctx.Err(); err != nil {
			return nil, next, false, err
		}
		data, size, err := readFilesAIRecord(ctx, reader)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, next, false, err
		}
		next += size
		var row filesAITranscriptRecord
		if json.Unmarshal(data, &row) != nil {
			usable = false
			continue
		}
		if span.Key.NativeID != "" && (row.SessionID != "" && row.SessionID != span.Key.NativeID ||
			row.Type == "session_meta" && row.Payload.ID != span.Key.NativeID) {
			usable = false
			continue
		}
		ts, stampErr := time.Parse(time.RFC3339Nano, row.Timestamp)
		if stampErr == nil &&
			(!span.Start.IsZero() && ts.Before(span.Start) || !span.End.IsZero() && ts.After(span.End)) {
			continue
		}
		var names []string
		var recognized bool
		switch span.Key.AgentID {
		case "claude":
			names, recognized = claudeFilesAIPaths(row)
			if filepath.IsAbs(row.CWD) {
				cwd = row.CWD
			}
		case "codex":
			names, recognized = codexFilesAIPaths(row)
			if row.Type == "turn_context" || row.Type == "event_msg" && (row.Payload.Type == "task_started" || row.Payload.Type == "turn_started") {
				turn = row.Payload.TurnID
			}
			if row.Type == "turn_context" && filepath.IsAbs(row.Payload.CWD) {
				cwd = row.Payload.CWD
			}
			if span.TurnID != "" && turn != "" && turn != span.TurnID {
				names = nil
			}
		}
		usable = usable && recognized
		if span.RequireTimestamp && stampErr != nil {
			continue
		}
		for _, name := range names {
			if name == "" || strings.ContainsRune(name, 0) {
				continue
			}
			if filepath.IsLocal(name) && filepath.IsAbs(cwd) {
				name = filepath.Join(cwd, name)
			}
			if filepath.IsAbs(name) {
				paths = append(paths, filepath.Clean(name))
			}
		}
	}
	if !usable {
		paths = nil
	}
	return paths, next, usable, nil
}

func claudeFilesAIPaths(row filesAITranscriptRecord) ([]string, bool) {
	switch row.Type {
	case "assistant":
		if row.IsSidechain {
			return nil, true
		}
		var blocks []struct {
			Type, Name string
			Input      struct {
				FilePath string `json:"file_path"`
			}
		}
		if err := json.Unmarshal(row.Message.Content, &blocks); err != nil {
			return nil, false
		}
		var paths []string
		for _, block := range blocks {
			if block.Type != "tool_use" {
				continue
			}
			switch block.Name {
			case "Edit", "Write", "MultiEdit", "NotebookEdit":
				paths = append(paths, block.Input.FilePath)
			}
		}
		return paths, true
	case "user", "system", "summary", "progress", "result", "queue-operation", "file-history-snapshot",
		"attachment", "custom-title", "session-title", "last-prompt", "agent-name", "pr-link", "mode", "permission-mode":
		return nil, true
	}
	return nil, false
}

func codexFilesAIPaths(row filesAITranscriptRecord) ([]string, bool) {
	switch row.Type {
	case "response_item":
		if row.Payload.Name != "apply_patch" {
			return nil, true
		}
		var names []string
		var err error
		switch row.Payload.Type {
		case "custom_tool_call":
			err = json.Unmarshal(row.Payload.Input, &names)
		case "function_call":
			err = json.Unmarshal(row.Payload.Arguments, &names)
		default:
			return nil, true
		}
		return names, err == nil
	case "session_meta", "turn_context", "event_msg", "compacted":
		return nil, true
	}
	return nil, false
}

func walkFilesAICodexMeta(ctx context.Context, root, cwd string, visit func(terminalChatCandidate)) error {
	want := canonicalChatDirectory(cwd)
	return filepath.WalkDir(filepath.Join(root, "sessions"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), "rollout-") || !strings.HasSuffix(entry.Name(), ".jsonl") {
			return nil
		}
		file, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer file.Close()
		line, err := bufio.NewReaderSize(file, 32<<10).ReadSlice('\n')
		if err != nil {
			return nil
		}
		var row struct {
			Type    string
			Payload struct {
				ID, CWD, Originator string
				Timestamp           time.Time
			}
		}
		if json.Unmarshal(line, &row) == nil && row.Type == "session_meta" &&
			row.Payload.Originator == "codex-tui" && canonicalChatDirectory(row.Payload.CWD) == want &&
			agent.ValidSessionID("codex", row.Payload.ID) && strings.HasSuffix(entry.Name(), "-"+row.Payload.ID+".jsonl") {
			visit(terminalChatCandidate{ChatCandidate: ipc.ChatCandidate{ID: row.Payload.ID}, started: row.Payload.Timestamp})
		}
		return nil
	})
}
