package ipc

import "golang.org/x/sys/unix"

func exchangePaths(legacy, root string) error {
	return unix.Renameat2(unix.AT_FDCWD, legacy, unix.AT_FDCWD, root, unix.RENAME_EXCHANGE)
}
