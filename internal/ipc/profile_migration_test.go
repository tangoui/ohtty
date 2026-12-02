//go:build darwin || linux

package ipc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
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
	if err := os.Remove(legacy); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewProfile(root)
	if err != nil || HostProfile(reopened, "pane") != endpoint {
		t.Fatalf("lost alias changed migrated host: %v, %v", reopened, err)
	}
}

func TestMigrateProfilePreservesUnknownLegacyData(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{".ohssh-dev", ".ohtty-dev"} {
		if err := os.Mkdir(filepath.Join(home, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	unknown := filepath.Join(home, ".ohssh-dev", "saved-session")
	if err := os.WriteFile(unknown, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	profile, err := NewProfile(filepath.Join(home, ".ohtty-dev"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateProfile(profile, func(Profile) error {
		t.Fatal("migration attempted shutdown with conflicting profiles")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(unknown); err != nil || string(data) != "keep me" {
		t.Fatalf("legacy file = %q, %v", data, err)
	}
}

func TestReconcileLegacyQueueKeepsCanonicalHostsAndPendingEvents(t *testing.T) {
	home := t.TempDir()
	legacy, root := filepath.Join(home, ".ohssh"), filepath.Join(home, ".ohtty")
	for _, dir := range []string{legacy, root} {
		if err := os.MkdirAll(filepath.Join(dir, "pending-hooks"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const name = ".hook-same.json"
	queued := filepath.Join(legacy, "pending-hooks", name)
	if err := os.WriteFile(queued, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := os.Chtimes(queued, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pending-hooks", name), []byte("canonical"), 0600); err != nil {
		t.Fatal(err)
	}
	profile, err := NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	migrated, err := MigrateProfile(profile, func(Profile) error {
		t.Fatal("queue recovery attempted to stop the legacy daemon")
		return nil
	})
	if err != nil || migrated != profile {
		t.Fatalf("migration changed canonical profile: %v, %v", migrated, err)
	}
	if resolved, err := NewProfile(legacy); err != nil || resolved != profile {
		t.Fatalf("resolving repaired alias changed canonical profile: %v, %v", resolved, err)
	}
	files, err := os.ReadDir(filepath.Join(root, "pending-hooks"))
	if err != nil || len(files) != 2 {
		t.Fatalf("pending events = %v, %v", files, err)
	}
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(root, "pending-hooks", file.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if file.Name() == name {
			if string(data) != "canonical" {
				t.Fatalf("canonical event replaced: %q", data)
			}
			continue
		}
		if info, err := file.Info(); err != nil || string(data) != "legacy" || !info.ModTime().Equal(stamp) {
			t.Fatalf("merged event = %q, %v, %v", data, info, err)
		}
	}
}
