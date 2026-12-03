package daemon

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func workspaceFileIdentity(file *os.File, _ os.FileInfo) string {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err == nil && (info.FileIndexHigh != 0 || info.FileIndexLow != 0) {
		return fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
	}
	return ""
}
