package claude

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeSavedHistory(t *testing.T) {
	root := t.TempDir()
	project := t.TempDir()
	id := "12345678-1234-1234-1234-123456789012"
	folder := filepath.Join(root, "projects", EncodedProject(project))
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	input := `{"type":"user","uuid":"a","message":{"role":"user","content":"Continue the fixture"}}
{"type":"assistant","uuid":"b","message":{"role":"assistant","content":[{"type":"text","text":"Saved reply"},{"type":"tool_use","id":"tool","name":"Read"}]}}
{"type":"assistant","isSidechain":true,"uuid":"c","message":{"role":"assistant","content":"other agent"}}
{"type":"user","uuid":"d","message":`
	if err := os.WriteFile(filepath.Join(folder, id+".jsonl"), []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := savedHistory(root, project, id)
	if err != nil || len(got) != 3 || got[0].Text != "Continue the fixture" || got[1].Text != "Saved reply" || got[2].Kind != "history-tool" {
		t.Fatalf("history: %+v %v", got, err)
	}
}
