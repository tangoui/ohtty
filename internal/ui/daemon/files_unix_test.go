//go:build unix

package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestPreviewReportsNamedPipeWithoutOpening(t *testing.T) {
	dir := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(dir, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	preview, err := readFilePreview(root, "pipe")
	if err != nil || preview.Special != "pipe" || len(preview.Data) != 0 {
		t.Fatalf("named pipe preview = %+v, %v", preview, err)
	}
}
