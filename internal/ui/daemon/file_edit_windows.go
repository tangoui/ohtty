package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

func renameInspectionFile(root *os.Root, from, to string) error {
	target, err := resolveInspectionPath(root, []byte(from))
	if err != nil {
		return err
	}
	path := string(target.Absolute)
	source, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	dest, err := windows.UTF16PtrFromString(filepath.Join(filepath.Dir(path), filepath.Base(to)))
	if err != nil {
		return err
	}
	return windows.MoveFileEx(source, dest, 0)
}

type shellUnknown struct{ vtable *[23]uintptr }

func trashInspectionPath(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const apartmentThreaded = 2
	if err := windows.CoInitializeEx(0, apartmentThreaded); err != nil && err != windows.Errno(1) {
		return "", err
	}
	defer windows.CoUninitialize()
	coCreate := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	makeShellItem := windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName")
	classOperation := windows.GUID{Data1: 0x3ad05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xb8, 0x5b, 0xdb, 0x8e, 0x09}}
	iidOperation := windows.GUID{Data1: 0x947aab5f, Data2: 0x0a5c, Data3: 0x4c13, Data4: [8]byte{0xb4, 0xd6, 0x4b, 0xf7, 0x83, 0x6f, 0xc9, 0xf8}}
	iidShellItem := windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
	var operation, item *shellUnknown
	const inprocServer = 1
	result, _, _ := coCreate.Call(uintptr(unsafe.Pointer(&classOperation)), 0, inprocServer, uintptr(unsafe.Pointer(&iidOperation)), uintptr(unsafe.Pointer(&operation)))
	if err := trashHRESULT(result); err != nil {
		return "", err
	}
	defer syscall.SyscallN(operation.vtable[2], uintptr(unsafe.Pointer(operation))) // Release
	result, _, _ = makeShellItem.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item)))
	if err := trashHRESULT(result); err != nil {
		return "", err
	}
	defer syscall.SyscallN(item.vtable[2], uintptr(unsafe.Pointer(item))) // Release
	const recycleOnDelete = 0x00080000
	const silentWithoutDialogs = 0x0004 | 0x0010 | 0x0400
	object := uintptr(unsafe.Pointer(operation))
	result, _, _ = syscall.SyscallN(operation.vtable[5], object, recycleOnDelete|silentWithoutDialogs) // SetOperationFlags
	if err := trashHRESULT(result); err != nil {
		return "", err
	}
	result, _, _ = syscall.SyscallN(operation.vtable[18], object, uintptr(unsafe.Pointer(item)), 0) // DeleteItem
	if err := trashHRESULT(result); err != nil {
		return "", err
	}
	result, _, _ = syscall.SyscallN(operation.vtable[21], object) // PerformOperations
	if err := trashHRESULT(result); err != nil {
		return "", err
	}
	var aborted int32
	result, _, _ = syscall.SyscallN(operation.vtable[22], object, uintptr(unsafe.Pointer(&aborted))) // GetAnyOperationsAborted
	if err := trashHRESULT(result); err != nil {
		return "", err
	}
	if aborted != 0 {
		return "", i18n.NewError("backend.trashCancelled")
	}
	return "", nil
}

func trashHRESULT(result uintptr) error {
	code := uint32(result)
	if int32(code) < 0 {
		return i18n.NewError("backend.trashWindowsFailed", "code", fmt.Sprintf("0x%08x", code))
	}
	return nil
}
