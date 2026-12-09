package daemon

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFileTrashMovesItemAndKeepsItsContents(t *testing.T) {
	source := filepath.Join(t.TempDir(), "ohtty-trash-test-"+rand.Text()+".txt")
	if err := os.WriteFile(source, []byte("recoverable contents"), 0600); err != nil {
		t.Fatal(err)
	}
	destination, err := trashInspectionPath(t.Context(), source)
	if err != nil || destination == "" || destination == source {
		t.Fatalf("trash returned %q, %v", destination, err)
	}
	t.Cleanup(func() { _ = os.Remove(destination) })
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source remains: %v", err)
	}
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != "recoverable contents" {
		t.Fatalf("trashed contents %q, %v", data, err)
	}
}
