package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestSweepStaleHostLocks(t *testing.T) {
	root := t.TempDir()
	touch := func(name string) string {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	stale := touch("p-0000000000000001.sock.lock")
	staleChat := touch("c-0000000000000002.sock.lock")
	withKey := touch("p-0000000000000003.sock.lock")
	touch("p-0000000000000003.sock.key")
	held := touch("p-0000000000000004.sock.lock")
	release, err := lockHostFile(held, false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	other := touch("history.lock")

	d := &Daemon{profile: ipc.Profile{Root: root}, hosted: true}
	d.sweepStaleHostLocks()
	for _, path := range []string{stale, staleChat} {
		if fileExists(path) {
			t.Errorf("stale lock %s was kept", filepath.Base(path))
		}
	}
	for _, path := range []string{withKey, held, other} {
		if !fileExists(path) {
			t.Errorf("lock %s in use was removed", filepath.Base(path))
		}
	}
}
