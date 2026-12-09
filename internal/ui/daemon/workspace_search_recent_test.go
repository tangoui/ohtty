package daemon

import (
	"os"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestWorkspaceRecentlyModifiedFiles(t *testing.T) {
	dir := t.TempDir()
	for i, name := range []string{"a.go", "b.go", "c.go", ".hidden.go", "nested/other.go"} {
		file := putWorkspaceFile(t, dir, name, "")
		stamp := time.Unix(int64(1000+i), 0)
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	result, err := searchWorkspaceFiles(t.Context(), root, ipc.InspectionRequest{
		Root: dir, RecentFiles: true, HideDotfiles: true, Limit: 2,
	}, true, nil)
	if err != nil || !result.Limited || len(result.Matches) != 2 ||
		string(result.Matches[0].Path) != "c.go" || string(result.Matches[1].Path) != "b.go" {
		t.Fatalf("recent modifications: %+v, %v", result, err)
	}
}
