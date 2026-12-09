//go:build darwin || linux

package daemon

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func foregroundCodexStartedAt(status ipc.HostState) time.Time {
	if status.PID <= 1 || status.ProcessKey == "" {
		return time.Time{}
	}
	cmd := exec.Command("/bin/ps", "-axww", "-o", "pid=,ppid=,pgid=,tpgid=,tty=,lstart=,comm=")
	cmd.Env = append(envscrub.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return time.Time{}
	}
	return codexProcessStart(string(out), status)
}

func codexProcessStart(output string, status ipc.HostState) time.Time {
	type process struct {
		pid, parent, group, foreground, tty, started, program string
	}
	processes := make(map[string]process)
	for line := range strings.SplitSeq(output, "\n") {
		f := strings.Fields(line)
		if len(f) >= 11 {
			processes[f[0]] = process{f[0], f[1], f[2], f[3], f[4], strings.Join(f[5:10], " "), filepath.Base(strings.Join(f[10:], " "))}
		}
	}
	root := processes[strconv.Itoa(status.PID)]
	if root.pid == "" || root.started != status.ProcessKey || root.foreground == "-1" || root.foreground == "0" {
		return time.Time{}
	}
	var started time.Time
	for _, p := range processes {
		if p.tty != root.tty || p.group != root.foreground || p.program != "codex" {
			continue
		}
		for ancestor := p; ancestor.pid != "" && ancestor.pid != "1"; ancestor = processes[ancestor.parent] {
			if ancestor.pid == root.pid {
				if !started.IsZero() {
					return time.Time{}
				}
				started, _ = time.ParseInLocation(time.ANSIC, p.started, time.Local)
				break
			}
		}
	}
	return started
}
