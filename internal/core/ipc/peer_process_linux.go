package ipc

import (
	"bytes"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"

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
		u, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err == nil && int(u.Uid) == os.Geteuid() {
			pid = int(u.Pid)
		}
	}); err != nil {
		return 0
	}
	return pid
}

func LookupProcess(pid int) (ProcessIdentity, bool) {
	if pid <= 1 {
		return ProcessIdentity{}, false
	}
	base := "/proc/" + strconv.Itoa(pid)
	data, err := os.ReadFile(base + "/stat")
	if err != nil {
		return ProcessIdentity{}, false
	}
	end := bytes.LastIndexByte(data, ')')
	start := bytes.IndexByte(data, '(')
	if start < 0 || end < start {
		return ProcessIdentity{}, false
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 || fields[0] == "Z" {
		return ProcessIdentity{}, false
	}
	ppid, errParent := strconv.Atoi(fields[1])
	birth, errBirth := strconv.ParseInt(fields[19], 10, 64)
	if errParent != nil || errBirth != nil || birth == 0 {
		return ProcessIdentity{}, false
	}
	name := string(data[start+1 : end])
	process := ProcessIdentity{PID: pid, Parent: ppid, Birth: birth, Name: name}
	args, err := os.ReadFile(base + "/cmdline")
	if err == nil {
		process.Executable, _ = os.Readlink(base + "/exe")
		_, rest, _ := bytes.Cut(args, []byte{0})
		first, _, _ := bytes.Cut(rest, []byte{0})
		process.FirstArg = string(first)
		process.SharedCodex = strings.HasPrefix(name, "codex") && isSharedCodexArg(process.FirstArg)
	}
	return process, true
}

func connectionProcessVersion(conn net.Conn) (int, uint32) {
	return ConnectionPID(conn), 0
}

func processExecVersion(int) (uint32, bool) { return 0, true }
