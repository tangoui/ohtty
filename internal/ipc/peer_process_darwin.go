package ipc

import (
	"bytes"
	"encoding/binary"
	"github.com/ebitengine/purego"
	"net"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func ConnectionPID(conn net.Conn) int {
	c, ok := conn.(syscall.Conn)
	if !ok {
		return 0
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return 0
	}
	var pid int
	if err := raw.Control(func(fd uintptr) {
		pid, _ = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return 0
	}
	return pid
}

func LookupProcess(pid int) (ProcessIdentity, bool) {
	if pid <= 1 {
		return ProcessIdentity{}, false
	}
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(p.Proc.P_pid) != pid || p.Proc.P_stat == 5 || p.Proc.P_starttime.Sec == 0 {
		return ProcessIdentity{}, false
	}
	name := unix.ByteSliceToString(p.Proc.P_comm[:])
	result := ProcessIdentity{PID: pid, Parent: int(p.Eproc.Ppid), Birth: p.Proc.P_starttime.Nano(), Name: name}
	data, err := unix.SysctlRaw("kern.procargs2", pid)
	if err == nil {
		result.Executable, result.FirstArg = darwinProcessArgs(data)
		result.SharedCodex = strings.HasPrefix(name, "codex") && isSharedCodexArg(result.FirstArg)
	}
	return result, true
}

func darwinProcessArgs(data []byte) (string, string) {
	if len(data) < 5 {
		return "", ""
	}
	path, args, ok := bytes.Cut(data[4:], []byte{0})
	if !ok {
		return "", ""
	}
	args = bytes.TrimLeft(args, "\x00")
	_, args, ok = bytes.Cut(args, []byte{0})
	if !ok || binary.NativeEndian.Uint32(data[:4]) < 2 {
		return string(path), ""
	}
	first, _, _ := bytes.Cut(args, []byte{0})
	return string(path), string(first)
}

// LOCAL_PEERTOKEN holds the audit token captured by the kernel for the
// connection. PROC_PIDUNIQIDENTIFIERINFO reports the live pidversion.
const (
	localPeerToken              = 0x006
	procPIDUniqueIdentifierInfo = 17
)

var peerProcessAPI = sync.OnceValue(func() struct {
	getsockopt func(int32, int32, int32, unsafe.Pointer, *uint32) int32
	pidinfo    func(int32, int32, uint64, unsafe.Pointer, int32) int32
} {
	var api struct {
		getsockopt func(int32, int32, int32, unsafe.Pointer, *uint32) int32
		pidinfo    func(int32, int32, uint64, unsafe.Pointer, int32) int32
	}
	if symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, "getsockopt"); err == nil {
		purego.RegisterFunc(&api.getsockopt, symbol)
	}
	if symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, "proc_pidinfo"); err == nil {
		purego.RegisterFunc(&api.pidinfo, symbol)
	}
	return api
})

func connectionProcessVersion(conn net.Conn) (int, uint32) {
	c, ok := conn.(syscall.Conn)
	api := peerProcessAPI()
	if !ok || api.getsockopt == nil {
		return 0, 0
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, 0
	}
	var token [8]uint32
	size := uint32(unsafe.Sizeof(token))
	var rc int32
	if err := raw.Control(func(fd uintptr) {
		rc = api.getsockopt(int32(fd), unix.SOL_LOCAL, localPeerToken, unsafe.Pointer(&token), &size)
	}); err != nil || rc != 0 || size != uint32(unsafe.Sizeof(token)) {
		return 0, 0
	}
	return int(token[5]), token[7]
}

func processExecVersion(pid int) (uint32, bool) {
	api := peerProcessAPI()
	if api.pidinfo == nil {
		return 0, false
	}
	var info struct {
		uuid                              [16]byte
		uniqueID, parentUniqueID          uint64
		pidVersion, originalParentVersion uint32
		reserved                          [2]uint64
	}
	size := int32(unsafe.Sizeof(info))
	n := api.pidinfo(int32(pid), procPIDUniqueIdentifierInfo, 0, unsafe.Pointer(&info), size)
	return info.pidVersion, n == size
}
