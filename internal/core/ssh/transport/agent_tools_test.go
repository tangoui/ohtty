package transport

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestCachedAgentInventoryReusesSSHPathAndVersions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	dir := filepath.Join(t.TempDir(), "agent's bin")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(dir, "claude")
	if err := os.WriteFile(executable, []byte("remote binary fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	var logins, versions atomic.Int32
	run := func(ctx context.Context, command string, _ int, _ bool) ([]byte, error) {
		if strings.HasPrefix(command, "PATH=") {
			if !strings.Contains(command, " exec "+quote(executable)+" --version") {
				t.Errorf("unexpected version command: %q", command)
			}
			versions.Add(1)
			return []byte("claude 1.2.3"), nil
		}
		// Use the fixture PATH as the remote login shell would return it.
		if value, login := strings.CutPrefix(command, "sh -lc "); login {
			logins.Add(1)
			command = "sh -c " + value
		}
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
		cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + filepath.Dir(dir)}
		return cmd.Output()
	}

	scan := ipc.AgentInventoryScan{}
	refresh := func(wantLogins, wantVersions int32) {
		t.Helper()
		items, next, err := cachedAgentInventory(t.Context(), scan, run)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 0 || items[0].Login.Version != "1.2.3" || next.LoginPath == "" {
			t.Fatalf("invalid SSH inventory: %+v", next)
		}
		scan = next
		if logins.Load() != wantLogins || versions.Load() != wantVersions {
			t.Fatalf("login probes=%d version probes=%d, want %d and %d", logins.Load(), versions.Load(), wantLogins, wantVersions)
		}
	}
	refresh(1, 1)
	refresh(1, 1)
	mtime := time.Now().Add(-time.Minute)
	if err := os.Chtimes(executable, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	refresh(1, 2)
	scan.LoginPathAt = time.Now().Add(-2 * time.Hour)
	refresh(2, 2)
}
