package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func TestFilesAITranscriptPaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		want []string
		ok   bool
	}{
		{"claude", []string{"a.go", "带 空格.go", "quoted\".go", "n.ipynb"}, true},
		{"codex", []string{"a.go", "带 空格.go", "d.go", "second.go"}, true},
		{"unknown", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records, err := os.ReadFile(filepath.Join("testdata", "files_ai", tc.name+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			want := make([]string, len(tc.want))
			for i, name := range tc.want {
				want[i] = filepath.Join(cwd, name)
			}
			provider := agent.ID(tc.name)
			if !tc.ok {
				provider = "codex"
			}
			got, next, ok, err := readFilesAIPaths(t.Context(), bytes.NewReader(records), filesAITranscriptSpan{
				Key: model.ConversationKey{AgentID: provider}, Through: int64(len(records)), CWD: cwd,
			})
			if err != nil || ok != tc.ok || next != int64(len(records)) || !slices.Equal(got, want) {
				t.Fatalf("paths=%q next=%d usable=%t err=%v", got, next, ok, err)
			}
		})
	}
}

func TestFilesAITranscriptLongAndPartial(t *testing.T) {
	cwd := t.TempDir()
	long := strings.Repeat("x", (1<<20)+5)
	cases := map[agent.ID]string{
		"claude": fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Write","input":{"content":%q,"file_path":"long.go"}}]}}`, long),
		"codex": fmt.Sprintf(`{"type":"response_item","payload":{"type":"custom_tool_call","input":%q,"name":"apply_patch"}}`,
			"*** Begin Patch\n*** Update File: long.go\n+"+long+"\n*** End Patch"),
	}
	for provider, line := range cases {
		prefix := "old bytes\n"
		records := prefix + line + "\n" + line
		span := filesAITranscriptSpan{Key: model.ConversationKey{AgentID: provider}, From: int64(len(prefix)), Through: int64(len(records)), CWD: cwd}
		paths, next, ok, err := readFilesAIPaths(t.Context(), strings.NewReader(records), span)
		if err != nil || !ok || next != int64(len(prefix)+len(line)+1) || !slices.Equal(paths, []string{filepath.Join(cwd, "long.go")}) {
			t.Fatalf("%s: paths=%q offset=%d usable=%t err=%v", provider, paths, next, ok, err)
		}
		span.From, span.Through = next, span.Through+1
		paths, next, ok, err = readFilesAIPaths(t.Context(), strings.NewReader(records+"\n"), span)
		if err != nil || !ok || next != span.Through || len(paths) != 1 {
			t.Fatalf("%s: completed line: %q %d %t %v", provider, paths, next, ok, err)
		}
	}
	paths, _, ok, err := readFilesAIPaths(t.Context(), failingFilesAIRead{}, filesAITranscriptSpan{Through: 10})
	if err == nil || ok || len(paths) != 0 {
		t.Fatal("read failure returned exact paths")
	}
}

type failingFilesAIRead struct{}

func (failingFilesAIRead) ReadAt([]byte, int64) (int, error) {
	return 0, errors.New("forced read failure")
}

func TestFilesAITranscriptIdentity(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	profile, err := chatIdentity("codex")
	if err != nil {
		t.Fatal(err)
	}
	const id = "12345678-1234-4234-8234-123456789abc"
	key := model.ConversationKey{AgentID: "codex", ProfileID: profile, NativeID: id}
	dir := filepath.Join(root, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-fixture-"+id+".jsonl")
	if err := os.WriteFile(path, []byte("fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file, cursor, err := openFilesAITranscript(t.Context(), key, "", store.FilesAICursor{})
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cursor.Offset = 8
	truncated := cursor
	truncated.Offset++
	if f, _, err := openFilesAITranscript(t.Context(), key, "", truncated); err == nil {
		f.Close()
		t.Fatal("accepted shortened record")
	}
	wrong := key
	wrong.ProfileID = "another"
	if f, _, err := openFilesAITranscript(t.Context(), wrong, "", cursor); err == nil {
		f.Close()
		t.Fatal("accepted wrong profile")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("different\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if f, _, err := openFilesAITranscript(t.Context(), key, "", cursor); err == nil {
		f.Close()
		t.Fatal("accepted replaced record")
	}
}

func TestFilesAITranscriptTurnBoundary(t *testing.T) {
	cwd := t.TempDir()
	records := ""
	for _, second := range []int{0, 2, 4} {
		records += fmt.Sprintf(`{"type":"assistant","timestamp":"2026-01-01T00:00:0%dZ","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"%d.go"}}]}}`, second, second) + "\n"
	}
	start := time.Date(2026, 1, 1, 0, 0, 1, 0, time.UTC)
	paths, _, ok, err := readFilesAIPaths(t.Context(), strings.NewReader(records), filesAITranscriptSpan{
		Key: model.ConversationKey{AgentID: "claude"}, Through: int64(len(records)), CWD: cwd, Start: start, End: start.Add(2 * time.Second),
	})
	if err != nil || !ok || !slices.Equal(paths, []string{filepath.Join(cwd, "2.go")}) {
		t.Fatalf("cross-turn paths=%q usable=%t err=%v", paths, ok, err)
	}
}
