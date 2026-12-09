package daemon

import (
	"bufio"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

type terminalChatCandidate struct {
	ipc.ChatCandidate
	started time.Time
}

func (c terminalChatCandidate) forLanguage(language i18n.Language) ipc.ChatCandidate {
	candidate := c.ChatCandidate
	if candidate.Title == "" {
		candidate.Title = i18n.T(language, "backend.unnamedChat")
	}
	return candidate
}

func canonicalChatDirectory(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return filepath.Clean(dir)
}

func terminalChatCandidates(root string, provider agent.ID, cwd string) []terminalChatCandidate {
	want := canonicalChatDirectory(cwd)
	var candidates []terminalChatCandidate
	read := func(path string) {
		if candidate, ok := readTerminalChatCandidate(path, provider, want); ok {
			candidates = append(candidates, candidate)
		}
	}
	switch provider {
	case "claude":
		dirs := []string{claude.EncodedProject(cwd)}
		if canonical := claude.EncodedProject(want); canonical != dirs[0] {
			dirs = append(dirs, canonical)
		}
		for _, dir := range dirs {
			project := filepath.Join(root, "projects", dir)
			entries, _ := os.ReadDir(project)
			for _, entry := range entries {
				if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".jsonl") {
					read(filepath.Join(project, entry.Name()))
				}
			}
		}
	case "codex":
		_ = filepath.WalkDir(filepath.Join(root, "sessions"), func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), "rollout-") && strings.HasSuffix(entry.Name(), ".jsonl") {
				read(path)
			}
			return nil
		})
	case "qwen-code":
		candidates = qwenTerminalCandidates(root, want)
	case "kimi":
		candidates = kimiTerminalCandidates(root, want)
	case "copilot":
		candidates = copilotTerminalCandidates(root, want)
	}
	slices.SortStableFunc(candidates, func(a, b terminalChatCandidate) int { return b.Updated.Compare(a.Updated) })
	return candidates
}

func readTerminalChatCandidate(path string, provider agent.ID, cwd string) (terminalChatCandidate, bool) {
	file, err := os.Open(path)
	if err != nil {
		return terminalChatCandidate{}, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return terminalChatCandidate{}, false
	}
	scanner := bufio.NewScanner(io.LimitReader(file, 2<<20))
	scanner.Buffer(make([]byte, 8192), 1<<20)
	candidate := terminalChatCandidate{ChatCandidate: ipc.ChatCandidate{Updated: info.ModTime()}}
	for scanner.Scan() {
		var row struct {
			Type, CWD, SessionID string
			Timestamp            time.Time
			IsSidechain, IsMeta  bool
			Payload              json.RawMessage
			Message              struct{ Content json.RawMessage }
		}
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			continue
		}
		if provider == "claude" {
			if row.IsSidechain || row.IsMeta || row.CWD == "" || (row.Type != "user" && row.Type != "assistant") {
				continue
			}
			if canonicalChatDirectory(row.CWD) != cwd || row.SessionID != strings.TrimSuffix(filepath.Base(path), ".jsonl") {
				return terminalChatCandidate{}, false
			}
			candidate.ID, candidate.started = row.SessionID, row.Timestamp
			if row.Type == "user" {
				candidate.Title = transcriptTitle(row.Message.Content)
			}
			break
		}
		var payload struct {
			Type, ID, CWD, Originator, Message string
			Timestamp                          time.Time
		}
		if json.Unmarshal(row.Payload, &payload) != nil {
			continue
		}
		if row.Type == "session_meta" {
			if payload.CWD == "" || canonicalChatDirectory(payload.CWD) != cwd ||
				!strings.HasSuffix(filepath.Base(path), "-"+payload.ID+".jsonl") {
				return terminalChatCandidate{}, false
			}
			candidate.ID, candidate.started = payload.ID, payload.Timestamp
			// Editor, app-server and exec sessions can be selected explicitly,
			// but cannot establish the identity of an interactive terminal.
			if payload.Originator != "codex-tui" {
				candidate.started = time.Time{}
			}
		} else if row.Type == "event_msg" && payload.Type == "user_message" {
			candidate.Title = model.ChatTitle(payload.Message)
			break
		}
	}
	return candidate, validAgentID(candidate.ID)
}

func transcriptTitle(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) == nil {
		return model.ChatTitle(value)
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(raw, &blocks) == nil {
		for _, block := range blocks {
			if block.Type == "text" {
				return model.ChatTitle(block.Text)
			}
		}
	}
	return ""
}

func terminalTranscriptID(pane model.Pane, candidates []terminalChatCandidate) string {
	if pane.AgentStartedAt.IsZero() {
		return ""
	}
	start := pane.AgentStartedAt.Add(-2 * time.Second)
	end := pane.AgentStoppedAt
	if end.IsZero() {
		end = time.Now()
	}
	end = end.Add(time.Second)
	codex := pane.Agent == model.Codex || pane.Command.AgentKind() == model.Codex
	if codex {
		start = pane.AgentStartedAt
		if deadline := start.Add(time.Minute); deadline.Before(end) {
			end = deadline
		}
	}
	var id string
	for _, candidate := range candidates {
		if candidate.started.IsZero() || candidate.started.Before(start) || codex && candidate.started.Equal(start) || candidate.started.After(end) {
			continue
		}
		if id != "" && id != candidate.ID {
			return ""
		}
		id = candidate.ID
	}
	return id
}
