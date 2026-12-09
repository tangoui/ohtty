package ipc

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

// MigrateProfile escorts an old installation out of its daemon, then renames
// its profile without changing the identities of the detached hosts.
func MigrateProfile(p Profile, stop func(Profile) error) (Profile, error) {
	legacy := siblingProfile(p.Root, ".ohtty", ".ohssh")
	if legacy == "" {
		return p, nil
	}
	if _, err := os.Lstat(legacy); errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	unlock, err := lockUpgrade(p.Root + "-migration.lock")
	if err != nil {
		return useCanonicalProfile(p, legacy, err)
	}
	defer unlock()
	if migratedAlias(legacy, p.Root) {
		p.LegacyRoot = legacyHostRoot(legacy, p.Root)
		return p, nil
	}
	if info, err := os.Lstat(p.Root); err == nil && info.IsDir() {
		err := reconcileLegacyQueue(legacy, p.Root)
		return useCanonicalProfile(p, legacy, err)
	}
	if err := migrateLegacyProfile(p, legacy, stop); err != nil {
		return useCanonicalProfile(p, legacy, err)
	}
	p.LegacyRoot = legacy
	return p, nil
}

func useCanonicalProfile(p Profile, legacy string, reason error) (Profile, error) {
	if reason != nil {
		log.Printf("could not migrate old data directory %s: %v", legacy, reason)
	}
	// Prepare normally protects a legacy-only installation from a process
	// creating the new directory before the daemon can attempt migration.
	if _, err := os.Lstat(p.Root); errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(p.Root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return p, err
		}
	}
	p.LegacyRoot = legacyHostRoot(legacy, p.Root)
	return p, nil
}

func migrateLegacyProfile(p Profile, legacy string, stop func(Profile) error) error {
	if _, err := os.Lstat(legacy); err != nil {
		return err
	}
	old := Profile{Root: legacy, legacyPipe: true}
	if p.Scope != "" {
		old.Scope = profileScope(legacy)
	}
	// A self-link can be left by an interruption between creating the
	// placeholder and the atomic exchange.
	target, err := os.Readlink(p.Root)
	if err == nil && target == filepath.Base(p.Root) {
		if err := os.Remove(p.Root); err != nil {
			return err
		}
	}
	if err := migrationSource(old); err != nil {
		return err
	}
	if _, err := os.Lstat(p.Root); !errors.Is(err, os.ErrNotExist) {
		return i18n.NewError("system.migrationTargetExists", "path", p.Root)
	}
	if err := stop(old); err != nil {
		return err
	}
	backup, err := backupProfile(old.Root, p.Root)
	if err != nil {
		return i18n.WrapError(err, "system.migrationBackupFailed", "error", err)
	}
	if err := exchangeProfile(old.Root, p.Root); err != nil {
		return i18n.WrapError(err, "system.migrationFailed", "path", backup, "error", err)
	}
	return nil
}

func reconcileLegacyQueue(legacy, root string) error {
	if err := migrationSource(Profile{Root: root}); err != nil {
		return err
	}
	if err := migrationSource(Profile{Root: legacy}); err != nil {
		return err
	}
	entries, err := os.ReadDir(legacy)
	if err != nil {
		return err
	}
	const pending = "pending-hooks"
	var hooks []os.DirEntry
	if len(entries) != 0 {
		if len(entries) != 1 || entries[0].Name() != pending || !entries[0].IsDir() {
			return i18n.NewError("system.migrationUnknownContent")
		}
		source := filepath.Join(legacy, pending)
		if err := migrationSource(Profile{Root: source}); err != nil {
			return err
		}
		hooks, err = os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, hook := range hooks {
			if !hook.Type().IsRegular() || !strings.HasPrefix(hook.Name(), ".hook-") {
				return i18n.NewError("system.migrationUnknownEvents")
			}
		}
		if err := Prepare(Profile{Root: filepath.Join(root, pending)}); err != nil {
			return err
		}
	}
	// An alias restored for a fresh profile must keep its existing host IDs.
	if !previousMigration(root) {
		marker, err := os.OpenFile(filepath.Join(root, canonicalHostIdentity), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			err = marker.Close()
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	archive := legacy + ".stale-" + time.Now().UTC().Format("20060102T150405Z") + "-" + rand.Text()
	if err := os.Rename(legacy, archive); err != nil {
		return err
	}
	var mergeErr error
	for _, hook := range hooks {
		if filepath.Ext(hook.Name()) != ".json" {
			continue
		}
		source := filepath.Join(archive, pending, hook.Name())
		// A hard link keeps the original timestamp for the queue's expiry check.
		target := filepath.Join(root, pending, hook.Name())
		err := os.Link(source, target)
		if errors.Is(err, os.ErrExist) {
			err = os.Link(source, filepath.Join(root, pending, ".hook-"+rand.Text()+".json"))
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			mergeErr = errors.Join(mergeErr, err)
		}
	}
	return errors.Join(mergeErr, os.Symlink(filepath.Base(root), legacy))
}

func backupProfile(source, root string) (string, error) {
	backup, err := os.MkdirTemp(filepath.Dir(root), filepath.Base(root)+"-migration-backup-"+time.Now().UTC().Format("20060102T150405Z")+"-")
	if err != nil {
		return "", err
	}
	err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == source {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(backup, relative)
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			// An active host may retire or atomically replace a temp file.
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			return os.Mkdir(target, info.Mode().Perm())
		case entry.Type()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyProfileFile(path, target, info.Mode().Perm())
		default:
			return nil
		}
	})
	if err != nil {
		return "", errors.Join(err, os.RemoveAll(backup))
	}
	return backup, nil
}

func copyProfileFile(source, target string, mode os.FileMode) error {
	in, err := os.Open(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}
