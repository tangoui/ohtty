package daemon

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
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
	write := func(id, cwd, source, originator string, when time.Time) {
		file, err := os.Create(filepath.Join(logDir, "rollout-"+id+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		encoder := json.NewEncoder(file)
		if err = encoder.Encode(map[string]any{"type": "session_meta", "payload": map[string]any{"id": id, "cwd": cwd, "source": source, "originator": originator, "timestamp": when}}); err != nil {
			t.Fatal(err)
		}
		if err = encoder.Encode(map[string]any{"type": "event_msg", "payload": map[string]string{"type": "user_message", "message": "fixture title"}}); err != nil {
			t.Fatal(err)
		}
	}
	write(matching, dir, "vscode", "codex-tui", started.Add(time.Second))
	write(other, t.TempDir(), "cli", "codex-tui", started.Add(time.Second))
	write(nonTerminal, dir, "cli", "codex_exec", started.Add(time.Second))
	pane := model.Pane{Agent: model.Codex, AgentStartedAt: started}
	candidates := terminalChatCandidates(root, "codex", dir)
	if len(candidates) != 2 || terminalTranscriptID(pane, candidates) != matching {
		t.Fatalf("single CLI transcript not found: %+v", candidates)
	}
	write(other, dir, "cli", "codex-tui", started.Add(2*time.Second))
	if got := terminalTranscriptID(pane, terminalChatCandidates(root, "codex", dir)); got != "" {
		t.Fatalf("ambiguous terminal guessed %q", got)
	}
	write(other, dir, "cli", "codex-tui", started.Add(-time.Second))
	if got := terminalTranscriptID(pane, terminalChatCandidates(root, "codex", dir)); got != matching {
		t.Fatalf("pre-launch rollout affected matching: %q", got)
	}
	pane.AgentStartedAt = started.Add(-10 * time.Minute)
	if got := terminalTranscriptID(pane, terminalChatCandidates(root, "codex", dir)); got != "" {
		t.Fatalf("late rollout matched an unrelated launch: %q", got)
	}
}

func TestCodexTerminalOpenRepairsStaleIdentity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	root, err := chatProviderRoot("codex")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := chatIdentity("codex")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	started := time.Now().Add(-10 * time.Second).UTC()
	const missing = "436ecb21-1234-4321-8765-123456789abc"
	const matching = "536ecb21-1234-4321-8765-123456789abc"
	const alternative = "636ecb21-1234-4321-8765-123456789abc"
	logDir := filepath.Join(root, "sessions")
	if err := os.MkdirAll(logDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeRollout := func(id string, at time.Time) {
		t.Helper()
		path := filepath.Join(logDir, "rollout-"+id+".jsonl")
		content, err := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{
			"id": id, "cwd": dir, "originator": "codex-tui", "timestamp": at,
		}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(content, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeRollout(matching, started.Add(time.Second))
	writeRollout(alternative, started.Add(-time.Minute))
	pane := model.Pane{ID: "pane", Agent: model.Codex, AgentID: missing, AgentProfile: profile,
		AgentStartedAt: started, AgentDirectory: dir, Status: model.Running, Command: model.Command{Kind: model.Shell},
		ConversationID: "conversation"}
	conversation := model.Conversation{ID: pane.ConversationID, CWD: dir,
		Key:   model.ConversationKey{AgentID: "codex", ProfileID: profile, HostID: "local", NativeID: missing},
		Owner: model.ConversationOwner{Surface: "terminal", Instance: pane.ID, Generation: 1}}
	tab := model.Tab{ID: "terminal", Kind: model.TerminalTab, Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}}
	db, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d := &Daemon{hosted: true, store: db, state: model.State{
		SchemaVersion: 1,
		Sessions:      []model.Session{{ID: "session", Name: "Fixture", Dir: dir, HostID: "local", ActiveTab: tab.ID, Tabs: []model.Tab{tab}}},
		Conversations: map[string]model.Conversation{conversation.ID: conversation},
	}}
	request := ipc.Control{SessionID: "session", PaneID: pane.ID,
		Chat: ipc.ChatRequest{ConversationID: conversation.ID, Generation: conversation.Owner.Generation}}
	result := d.terminalToChat(request)
	if result.Error != "" || result.State == nil {
		t.Fatalf("opening terminal chat failed: %+v", result)
	}
	if got := result.State.Session(request.SessionID).Pane(pane.ID).AgentID; got != matching {
		t.Errorf("pane retained wrong ID %q", got)
	}
	if got := result.State.Conversations[conversation.ID].Key.NativeID; got != matching {
		t.Errorf("conversation retained wrong ID %q", got)
	}
	if err := os.Remove(filepath.Join(logDir, "rollout-"+matching+".jsonl")); err != nil {
		t.Fatal(err)
	}
	result = d.forkTerminal(ipc.Control{SessionID: request.SessionID, TabID: tab.ID, PaneID: pane.ID})
	if result.Error != "" || result.ChatHandoffProblem == "" || len(result.ChatCandidates) != 1 || result.ChatCandidates[0].ID != alternative {
		t.Fatalf("missing rollout did not return recovery options: %+v", result)
	}
	request.Chat.NativeID = alternative
	result = d.terminalToChat(request)
	if result.Error != "" || result.State == nil {
		t.Fatalf("selecting a recent rollout failed: %+v", result)
	}
	if got := result.State.Conversations[conversation.ID].Key.NativeID; got != alternative {
		t.Fatalf("manual selection saved %q, want %q", got, alternative)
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
