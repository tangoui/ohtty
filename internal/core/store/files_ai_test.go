package store

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestFilesAIStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	empty, err := db.LoadFilesAI()
	if err != nil || len(empty.Repositories) != 0 {
		t.Fatalf("empty profile: %+v, %v", empty, err)
	}
	key := model.ConversationKey{AgentID: "claude", HostID: "local", ProfileID: "fixture", NativeID: "session"}
	raw := []byte{'f', 0xff}
	at := time.Unix(120, 0).UTC()
	state := FilesAIState{
		Cursors:      map[model.ConversationKey]FilesAICursor{key: {Offset: 4294967297}},
		Repositories: map[string][]FileAIMark{dir: {{Path: raw, Source: "exact", At: at}}},
		Panes:        map[string]FilesAIPane{"pane": {Key: key, StartedAt: at, LastTurnID: "turn"}},
	}
	if err := db.Save(model.NewState()); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveFilesAI(state); err != nil {
		t.Fatal(err)
	}
	if err := writeStoreJSON(filepath.Join(dir, "files-ai.json"), make(chan int)); err == nil {
		t.Fatal("encoding an unsupported value succeeded")
	}
	reopened, err := Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.LoadFilesAI()
	if err != nil || got.Cursors[key].Offset != 4294967297 ||
		!bytes.Equal(got.Repositories[dir][0].Path, raw) ||
		!got.Panes["pane"].StartedAt.Equal(at) || got.Panes["pane"].LastTurnID != "turn" {
		t.Fatalf("reopen: %+v, %v", got, err)
	}
	main, err := os.ReadFile(reopened.path)
	if err != nil || bytes.Contains(main, []byte("4294967297")) || bytes.Contains(main, []byte(`"exact"`)) {
		t.Fatalf("main state contains attribution or could not be read: %v", err)
	}
}

func TestFilesAIStoreEvictsOldest(t *testing.T) {
	state := FilesAIState{Repositories: map[string][]FileAIMark{}}
	for i := range 50 {
		state.Repositories[fmt.Sprintf("repo-%02d", i)] = []FileAIMark{{Path: []byte("file"), At: time.Unix(int64(i), 0)}}
	}
	for i := range 501 {
		state.Repositories["last"] = append(state.Repositories["last"], FileAIMark{
			Path: fmt.Appendf(nil, "file-%03d", i), At: time.Unix(60, 0), Sequence: uint64(i),
		})
	}
	state.Repositories["last"] = append(state.Repositories["last"], FileAIMark{Path: []byte("file-500"), At: time.Unix(61, 0)})
	state.TrimMarks()
	if _, exists := state.Repositories["repo-00"]; exists || len(state.Repositories) != 50 {
		t.Fatalf("wrong repository retention: %d, oldest exists=%t", len(state.Repositories), exists)
	}
	marks := state.Repositories["last"]
	if len(marks) != 500 || string(marks[0].Path) != "file-500" || string(marks[499].Path) != "file-001" {
		t.Fatalf("wrong path retention: %d", len(marks))
	}
}
