package ipc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func migrationSource(profile Profile) error {
	info, err := os.Lstat(profile.Root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a data directory", profile.Root)
	}
	return nil
}

func lockUpgrade(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{}); err != nil {
		f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

func exchangeProfile(legacy, root string) error {
	if err := os.Rename(legacy, root); err != nil {
		return err
	}
	if err := os.Symlink(filepath.Base(root), legacy); err != nil {
		return errors.Join(err, os.Rename(root, legacy))
	}
	return nil
}
