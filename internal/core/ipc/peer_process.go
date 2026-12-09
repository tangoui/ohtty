package ipc

import "net"

type ProcessIdentity struct {
	PID, Parent int
	Birth       int64
	Name        string
	Executable  string
	FirstArg    string
	SharedCodex bool
}

func isSharedCodexArg(arg string) bool {
	return arg == "app-server" || arg == "app-server-daemon"
}

// PeerProcess binds desktop privileges to the peer observed at accept time.
type PeerProcess struct {
	process ProcessIdentity
	version uint32
}

func CapturePeerProcess(conn net.Conn) PeerProcess {
	pid, version := connectionProcessVersion(conn)
	process, ok := LookupProcess(pid)
	peer := PeerProcess{process: process, version: version}
	if !ok || !peer.currentMatches(process) {
		return PeerProcess{}
	}
	return peer
}

func (p PeerProcess) currentMatches(process ProcessIdentity) bool {
	version, ok := processExecVersion(process.PID)
	return ok && p.matches(process, version)
}

func (p PeerProcess) matches(process ProcessIdentity, version uint32) bool {
	return p.process.PID > 1 && p.process.Birth != 0 && p.process.Executable != "" &&
		p.process.PID == process.PID && p.process.Birth == process.Birth &&
		p.process.Executable == process.Executable && p.process.FirstArg == process.FirstArg &&
		p.version == version
}

func (p PeerProcess) Current() (ProcessIdentity, bool) {
	process, ok := LookupProcess(p.process.PID)
	return process, ok && p.currentMatches(process)
}
