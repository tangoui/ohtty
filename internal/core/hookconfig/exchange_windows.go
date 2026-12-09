package hookconfig

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

func exchangeConfig(staged, target string) (bool, error) {
	backup := staged + ".previous"
	stagedName, err := windows.UTF16PtrFromString(staged)
	if err != nil {
		return false, err
	}
	targetName, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return false, err
	}
	backupName, err := windows.UTF16PtrFromString(backup)
	if err != nil {
		return false, err
	}
	ok, _, callErr := replaceFile.Call(uintptr(unsafe.Pointer(targetName)), uintptr(unsafe.Pointer(stagedName)),
		uintptr(unsafe.Pointer(backupName)), 0, 0, 0)
	if ok == 0 {
		return false, callErr
	}
	if err := os.Rename(backup, staged); err != nil {
		return false, fmt.Errorf("prior configuration retained at %s: %w", backup, err)
	}
	return true, nil
}
