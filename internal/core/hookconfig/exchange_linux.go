package hookconfig

import "golang.org/x/sys/unix"

func exchangeConfig(staged, target string) (bool, error) {
	err := unix.Renameat2(unix.AT_FDCWD, staged, unix.AT_FDCWD, target, unix.RENAME_EXCHANGE)
	return err == nil, err
}
