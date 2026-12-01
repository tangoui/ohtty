//go:build darwin || linux

package ipc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateProfileKeepsHostEndpointAndBacksUpData(t *testing.T) {
	home, err := os.MkdirTemp("", "rename-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	legacy := filepath.Join(home, ".ohssh")
	root := filepath.Join(home, ".ohtty")
	oldHost := HostProfile(Profile{Root: legacy}, "pane")
	listener, err := Listen(oldHost)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, name := range []string{"state.json", oldHost.Socket + ".lock", oldHost.Socket + ".key"} {
		if err := os.WriteFile(filepath.Join(legacy, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	oldLock, err := os.Stat(filepath.Join(legacy, oldHost.Socket+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := MigrateProfile(want, func(p Profile) error {
		if p.Root != legacy {
			t.Fatalf("old daemon root = %q", p.Root)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := HostProfile(profile, "pane")
	if endpoint.Root != root || endpoint.Socket != oldHost.Socket {
		t.Fatalf("old host changed: %v vs %v", oldHost, endpoint)
	}
	for _, name := range []string{legacy, root} {
		info, err := os.Stat(filepath.Join(name, endpoint.Socket+".lock"))
		if err != nil || !os.SameFile(oldLock, info) {
			t.Fatalf("host lock moved to a different inode at %s: %v", name, err)
		}
	}
	connection, err := Dial(context.Background(), endpoint)
	if err != nil {
		t.Fatal(err)
	}
	connection.Close()
	for _, path := range []string{legacy, root} {
		reopened, err := NewProfile(path)
		if err != nil || reopened != profile {
			t.Fatalf("reopening %s: profile=%v, err=%v", path, reopened, err)
		}
	}
	backups, err := filepath.Glob(root + "-migration-backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backup directories: %v, %v", backups, err)
	}
	data, err := os.ReadFile(filepath.Join(backups[0], "state.json"))
	if err != nil || string(data) != "state.json" {
		t.Fatalf("backed up state = %q, %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(backups[0], endpoint.Socket)); !os.IsNotExist(err) {
		t.Fatalf("backup contains live socket: %v", err)
	}
	if _, err := MigrateProfile(want, func(Profile) error {
		t.Fatal("repeated migration attempted old daemon shutdown")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateProfileRejectsTwoDirectories(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{".ohssh-dev", ".ohtty-dev"} {
		if err := os.Mkdir(filepath.Join(home, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	profile, err := NewProfile(filepath.Join(home, ".ohtty-dev"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateProfile(profile, func(Profile) error {
		t.Fatal("migration attempted shutdown with conflicting profiles")
		return nil
	}); err == nil {
		t.Fatal("migration accepted two real directories")
	}
}
