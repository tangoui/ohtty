//go:build darwin || linux

package ipc

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func migrationSource(profile Profile) error { return private(profile) }

func lockUpgrade(path string) (func(), error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(fd, unix.LOCK_EX)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		unix.Close(fd)
		return nil, err
	}
	return func() { _ = unix.Close(fd) }, nil
}

func exchangeProfile(legacy, root string) error {
	if err := os.Symlink(filepath.Base(root), root); err != nil {
		return err
	}
	if err := exchangePaths(legacy, root); err != nil {
		_ = os.Remove(root)
		return err
	}
	return nil
}
