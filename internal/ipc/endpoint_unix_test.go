//go:build darwin || linux

package ipc

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestUnixEndpointOwnership(t *testing.T) {
	root, err := os.MkdirTemp("", "oh-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	profile, err := NewProfile(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for path, perm := range map[string]os.FileMode{profile.Root: 0700, socketPath(profile): 0600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != perm {
			t.Fatalf("%s: %v, %v", path, info, err)
		}
	}
	if second, err := Listen(profile); err == nil {
		second.Close()
		t.Fatal("replaced active listener")
	}
	conn, err := Dial(t.Context(), profile)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	ln.Close()
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath(profile), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	stale.Close()
	replaced, err := Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	replaced.Close()
	if err := os.Symlink(profile.Root, socketPath(profile)); err != nil {
		t.Fatal(err)
	}
	if _, err := Dial(context.Background(), profile); err == nil {
		t.Fatal("dial followed endpoint symlink")
	}
	if duplicate, err := Listen(profile); err == nil {
		duplicate.Close()
		t.Fatal("listener replaced symlink")
	}
}
