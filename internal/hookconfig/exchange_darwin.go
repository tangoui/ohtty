package hookconfig

import "golang.org/x/sys/unix"

func exchangeConfig(staged, target string) (bool, error) {
	err := unix.RenamexNp(staged, target, unix.RENAME_SWAP)
	return err == nil, err
}
