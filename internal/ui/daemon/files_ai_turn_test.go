package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func filesAIRoundFixture(t *testing.T, db *store.Store, cwd string) (*Daemon, *terminal) {
	t.Helper()
	d, err := openDaemon(db, nil, ipc.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	term := &terminal{paneID: "pane", sessionID: "session", instance: "instance", cwd: cwd, agentKind: model.Claude}
	d.terminals[term.paneID] = term
	d.state.Sessions = []model.Session{{ID: "session", Name: "Fixture", HostID: "local", Dir: cwd, Root: &model.Node{PaneID: "pane"},
		Panes: []model.Pane{{ID: "pane", Command: model.Command{Kind: model.Claude}, Status: model.Running, CurrentDir: cwd, Agent: model.Claude,
			AgentDirectory: cwd, AgentID: "12345678-1234-4234-8234-123456789abc"}},
	}}
	return d, term
}

func TestFilesAIRoundLifecycle(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, term := filesAIRoundFixture(t, db, dir)
	var got []filesAIRound
	d.filesAI.onRound = func(round filesAIRound) { got = append(got, round) }
	start := time.Now()
	d.mu.Lock()
	d.startFilesAIRoundLocked(term, model.Claude, "", start, false)
	d.startFilesAIRoundLocked(term, model.Claude, "first", start.Add(time.Millisecond), true)
	d.finishFilesAIRoundLocked(term, model.Claude, "first", start.Add(2*time.Millisecond))
	d.finishFilesAIRoundLocked(term, model.Claude, "first", start.Add(3*time.Millisecond))
	d.finishFilesAIRoundLocked(term, model.Claude, "second", start.Add(4*time.Millisecond))
	d.mu.Unlock()
	d.filesAI.work.Wait()
	if len(got) != 2 || !got[0].Start.Equal(start.Add(time.Millisecond)) || !got[1].Start.Equal(got[0].End) || got[0].CWD != dir {
		t.Fatalf("unexpected rounds: %+v", got)
	}
	if filesAITerminalSubmission(&term.filesAIPaste, []byte("\x1b[200~hello\nworld\x1b[201~")) ||
		!filesAITerminalSubmission(&term.filesAIPaste, []byte("\r")) {
		t.Fatal("paste and submission were not distinguished")
	}
}

func TestFilesAIRoundResume(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude"))
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, term := filesAIRoundFixture(t, db, dir)
	pane := d.state.Session("session").Pane("pane")
	key, err := terminalConversationIdentity(*pane)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "claude", "projects", claude.EncodedProject(dir), pane.AgentID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	old := []byte(`{"type":"user","message":{"content":"earlier statement"}}` + "\n")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	file, cursor, err := openFilesAITranscript(t.Context(), key, dir, store.FilesAICursor{})
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	cursor.Offset = int64(len(old))
	d.filesAI.state.Cursors[key] = cursor
	d.filesAI.state.Panes[term.paneID] = store.FilesAIPane{
		Instance: term.instance, Key: key, Agent: model.Claude, LastTurnID: "old", LastEndedAt: time.Now().Add(-time.Second),
	}
	if err := db.SaveFilesAI(d.filesAI.state); err != nil {
		t.Fatal(err)
	}
	next, nextTerm := filesAIRoundFixture(t, db, dir)
	var paths []string
	next.filesAI.onRound = func(round filesAIRound) { paths = round.Exact }
	edit := []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"new.go"}}]}}` + "\n")
	if err := os.WriteFile(path, append(old, edit...), 0600); err != nil {
		t.Fatal(err)
	}
	next.mu.Lock()
	next.finishFilesAIRoundLocked(nextTerm, model.Claude, "old", time.Now())
	next.finishFilesAIRoundLocked(nextTerm, model.Claude, "new", time.Now())
	next.mu.Unlock()
	next.filesAI.work.Wait()
	got, err := db.LoadFilesAI()
	if err != nil || !slices.Equal(paths, []string{filepath.Join(dir, "new.go")}) || got.Cursors[key].Offset != int64(len(old)+len(edit)) {
		t.Fatalf("resumed paths=%q cursor=%+v err=%v", paths, got.Cursors[key], err)
	}
}

func TestFilesAIPrivacyGate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude"))
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, term := filesAIRoundFixture(t, db, dir)
	pane := d.state.Session("session").Pane("pane")
	key, err := terminalConversationIdentity(*pane)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "claude", "projects", claude.EncodedProject(dir), pane.AgentID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"type":"user","uuid":"fixture","message":{"role":"user","content":"chat history"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	done := make(chan struct{})
	d.filesAI.beforeRead = func(ctx context.Context) {
		close(entered)
		<-ctx.Done()
		close(done)
	}
	d.finishFilesAIRoundLocked(term, model.Claude, "one", time.Now())
	<-entered
	if err := d.SetSettings(model.Settings{FilesAIMarks: new(false)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("settings returned before the P2 read stopped")
	}
	if err := d.SetSettings(model.Settings{}); err != nil || d.State().Settings.FileAIMarksEnabled() {
		t.Fatalf("legacy settings changed privacy: %v", err)
	}
	d.startFilesAIRoundLocked(term, model.Claude, "", time.Now(), false)
	d.finishFilesAIRoundLocked(term, model.Claude, "two", time.Now())
	d.filesAI.work.Wait()
	history, err := readTerminalTranscript(model.Conversation{Key: key, CWD: dir}, 0, 1, i18n.English)
	if err != nil || len(history.Events) != 1 {
		t.Fatalf("chat history changed with P2 disabled: %+v %v", history, err)
	}
}
