package store

import (
	"github.com/tangoui/ohtty/internal/core/agent"
	"os"
	"testing"
)

func TestChatJournalReplay(t *testing.T) {
	journal := NewChatJournal(t.TempDir())
	cursor, err := journal.Append("conv", []agent.ChatEvent{{ID: "one", Kind: "message", Text: "first"}})
	if err != nil || cursor != 1 {
		t.Fatalf("append: %v %v", cursor, err)
	}
	path, _ := journal.path("conv")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("\"unfinished")
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	cursor, err = journal.Append("conv", []agent.ChatEvent{{ID: "one", Kind: "message"}, {ID: "two", Kind: "delta", Text: "second"}})
	if err != nil || cursor != 2 {
		t.Fatalf("recover: %v %v", cursor, err)
	}
	first, err := journal.Read("conv", 0, 1)
	if err != nil || len(first.Events) != 1 || first.Events[0].Text != "first" || !first.More {
		t.Fatalf("first: %+v %v", first, err)
	}
	next, err := journal.Read("conv", 1, 1)
	if err != nil || len(next.Events) != 1 || next.Events[0].Text != "second" || next.More {
		t.Fatalf("next: %+v %v", next, err)
	}
	if _, err := journal.Read("../conv", 0, 1); err == nil {
		t.Fatal("path traversal accepted")
	}
}
