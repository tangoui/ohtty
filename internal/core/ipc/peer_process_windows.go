package ipc

import (
	"net"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func ConnectionPID(conn net.Conn) int {
	c, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return 0
	}
	var pid uint32
	if windows.GetNamedPipeClientProcessId(windows.Handle(c.Fd()), &pid) != nil {
		return 0
	}
	return int(pid)
}

func LookupProcess(pid int) (ProcessIdentity, bool) {
	if pid <= 1 {
		return ProcessIdentity{}, false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ProcessIdentity{}, false
	}
	defer windows.CloseHandle(handle)
	var basic struct {
		exitStatus, peb, affinity, basePriority, processID, parentID uintptr
	}
	if windows.NtQueryInformationProcess(handle, windows.ProcessBasicInformation, unsafe.Pointer(&basic), uint32(unsafe.Sizeof(basic)), nil) != nil {
		return ProcessIdentity{}, false
	}
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(handle, &created, &exited, &kernel, &user) != nil || exited != (windows.Filetime{}) {
		return ProcessIdentity{}, false
	}
	var buf [1024]uint16
	size := uint32(len(buf))
	name, executable, first := "", "", ""
	if windows.QueryFullProcessImageName(handle, 0, &buf[0], &size) == nil {
		executable = windows.UTF16ToString(buf[:size])
		name = strings.TrimSuffix(strings.ToLower(filepath.Base(executable)), ".exe")
	}
	args, ok := windowsProcessArgs(handle)
	if !ok {
		executable = ""
	} else if len(args) > 1 {
		first = args[1]
	}
	return ProcessIdentity{PID: pid, Parent: int(basic.parentID), Birth: created.Nanoseconds(), Name: name,
		Executable: executable, FirstArg: first, SharedCodex: strings.HasPrefix(name, "codex") && isSharedCodexArg(first)}, true
}

func windowsProcessArgs(handle windows.Handle) ([]string, bool) {
	var size uint32
	_ = windows.NtQueryInformationProcess(handle, windows.ProcessCommandLineInformation, nil, 0, &size)
	if size < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) || size > 1<<16 {
		return nil, false
	}
	data := make([]byte, size)
	if windows.NtQueryInformationProcess(handle, windows.ProcessCommandLineInformation, unsafe.Pointer(&data[0]), size, &size) != nil {
		return nil, false
	}
	text := (*windows.NTUnicodeString)(unsafe.Pointer(&data[0]))
	args, err := windows.DecomposeCommandLine(text.String())
	return args, err == nil
}

func connectionProcessVersion(conn net.Conn) (int, uint32) {
	return ConnectionPID(conn), 0
}

func processExecVersion(int) (uint32, bool) { return 0, true }
