package daemon

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/agent/claude"
	"github.com/tangoui/ohtty/internal/model"
)

func TestTerminalTranscriptIdentityRejectsAmbiguousAndOtherDirectories(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	started := time.Now().Add(-time.Minute).UTC()
	logDir := filepath.Join(root, "sessions", "2026", "12", "01")
	if err := os.MkdirAll(logDir, 0700); err != nil {
		t.Fatal(err)
	}
	const matching = "136ecb21-1234-4321-8765-123456789abc"
	const other = "236ecb21-1234-4321-8765-123456789abc"
	const nonTerminal = "336ecb21-1234-4321-8765-123456789abc"
	write := func(id, cwd, source string, when time.Time) {
		file, err := os.Create(filepath.Join(logDir, "rollout-"+id+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		encoder := json.NewEncoder(file)
		if err = encoder.Encode(map[string]any{"type": "session_meta", "payload": map[string]any{"id": id, "cwd": cwd, "source": source, "timestamp": when}}); err != nil {
			t.Fatal(err)
		}
		if err = encoder.Encode(map[string]any{"type": "event_msg", "payload": map[string]string{"type": "user_message", "message": "fixture title"}}); err != nil {
			t.Fatal(err)
		}
	}
	write(matching, dir, "cli", started)
	write(other, t.TempDir(), "cli", started)
	write(nonTerminal, dir, "vscode", started)
	pane := model.Pane{AgentStartedAt: started}
	candidates := terminalChatCandidates(root, "codex", dir)
	if len(candidates) != 2 || terminalTranscriptID(pane, candidates) != matching {
		t.Fatalf("single CLI transcript not found: %+v", candidates)
	}
	write(other, dir, "cli", started)
	if got := terminalTranscriptID(pane, terminalChatCandidates(root, "codex", dir)); got != "" {
		t.Fatalf("ambiguous terminal guessed %q", got)
	}
}

func TestQwenTerminalCandidatesScope(t *testing.T) {
	root, project, foreign := t.TempDir(), t.TempDir(), t.TempDir()
	dir := filepath.Join(root, "projects", claude.EncodedProject(canonicalChatDirectory(project)), "chats")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	good := "f084a785-58b9-4e31-b2e0-9f3237548d74"
	bad := "0bf97db1-e6a9-4b3d-8208-f0f4fb285606"
	for id, workDir := range map[string]string{good: project, bad: foreign} {
		data, err := json.Marshal(map[string]any{"session_id": id, "work_dir": workDir, "started_at": 1796193481.253})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id+".runtime.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	rows := terminalChatCandidates(root, "qwen-code", project)
	if len(rows) != 1 || rows[0].ID != good || rows[0].started.Unix() != 1796193481 {
		t.Fatalf("unexpected candidates: %+v", rows)
	}
}

func TestKimiTerminalCandidatesScope(t *testing.T) {
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("KIMI_SHARE_DIR", root)
	want := canonicalChatDirectory(project)
	id := "6f1c2a3b-4d5e-4f60-8a7b-9c0d1e2f3a4b"
	dir := filepath.Join(root, "sessions", fmt.Sprintf("%x", md5.Sum([]byte(want))), id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "context.jsonl"), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if rows := terminalChatCandidates(root, "kimi", project); len(rows) != 1 || rows[0].ID != id {
		t.Fatalf("unexpected candidates: %+v", rows)
	}
}
