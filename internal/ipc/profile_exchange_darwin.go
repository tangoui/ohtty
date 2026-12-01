package ipc

import "golang.org/x/sys/unix"

func exchangePaths(legacy, root string) error {
	return unix.RenamexNp(legacy, root, unix.RENAME_SWAP)
}
