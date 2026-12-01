package ipc

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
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
		return p, err
	}
	defer unlock()
	if migratedAlias(legacy, p.Root) {
		p.LegacyRoot = legacy
		return p, nil
	}
	old := Profile{Root: legacy, legacyPipe: true}
	if p.Scope != "" {
		old.Scope = profileScope(legacy)
	}
	if err := migrationSource(old); err != nil {
		return p, err
	}
	// A self-link can be left by an interruption between creating the
	// placeholder and the atomic exchange.
	target, err := os.Readlink(p.Root)
	if err == nil && target == filepath.Base(p.Root) {
		if err := os.Remove(p.Root); err != nil {
			return p, err
		}
	}
	if _, err := os.Lstat(p.Root); !errors.Is(err, os.ErrNotExist) {
		return p, fmt.Errorf("无法迁移 %s，目标路径 %s 已存在或无法读取", legacy, p.Root)
	}
	if err := stop(old); err != nil {
		return p, err
	}
	backup, err := backupProfile(old.Root, p.Root)
	if err != nil {
		return p, fmt.Errorf("备份旧数据目录: %w", err)
	}
	if err := exchangeProfile(old.Root, p.Root); err != nil {
		return p, fmt.Errorf("迁移数据目录（已备份到 %s）: %w", backup, err)
	}
	p.LegacyRoot = legacy
	return p, nil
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
