package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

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
