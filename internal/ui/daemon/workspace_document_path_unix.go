//go:build darwin || linux

package daemon

import (
	"fmt"
	"os"
	"syscall"
)

func workspaceFileIdentity(_ *os.File, info os.FileInfo) string {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Ino != 0 {
		return fmt.Sprintf("%x:%x", stat.Dev, stat.Ino)
	}
	return ""
}
