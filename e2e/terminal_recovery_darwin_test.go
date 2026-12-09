package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/terminal/vt"
	"github.com/tangoui/tango/ui/theme"
	"golang.org/x/sys/unix"
)

func TestE2EPTYHostRecovery(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" {
		t.Skip("set TANGO_E2E=1")
	}
	root, err := os.MkdirTemp("", "oh-recover-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "ohtty")
	installed, staged := stageRecoveryUpgrade(t, root)
	if installed != "" {
		t.Setenv("HOME", t.TempDir())
		binary = filepath.Join(installed, "Contents", "Helpers", "ohtty.app", "Contents", "MacOS", "ohtty")
	} else if packaged := os.Getenv("OHTTY_RECOVERY_BINARY"); packaged != "" {
		binary = packaged
	} else if out, err := exec.Command("go", "build", "-tags", "tango_dev", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v\n%s", err, out)
	}
	path := root + ":/usr/bin:/bin:/usr/sbin:/sbin"
	for _, agent := range []string{"claude", "codex"} {
		fixture := "#!/bin/sh\nprintf 'FAKE_AGENT_ARG=%s\\n' \"$@\"\nexec sleep 600\n"
		if err := os.WriteFile(filepath.Join(root, agent), []byte(fixture), 0700); err != nil {
			t.Fatal(err)
		}
	}
	activeBinary := binary
	start := func() (*exec.Cmd, *client.Client, <-chan struct{}) {
		t.Helper()
		cmd := exec.Command(activeBinary, "daemon", "--data-dir", root)
		if installed != "" {
			main := filepath.Join(installed, "Contents", "MacOS", "ohtty")
			cmd = exec.Command(main, "exec-clean", activeBinary, "daemon", "--data-dir", root)
		}
		cmd.Env = append(os.Environ(), "PATH="+path, "HOME="+root,
			"CODEX_HOME="+filepath.Join(root, "codex-home"), "CLAUDE_CONFIG_DIR="+filepath.Join(root, "claude-home"))
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		wait := make(chan struct{})
		go func() { _ = cmd.Wait(); close(wait) }()
		t.Cleanup(func() {
			select {
			case <-wait:
			default:
				_ = cmd.Process.Kill()
				<-wait
			}
		})
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		var dialErr error
		for ctx.Err() == nil {
			remote, err := client.Dial(ctx, profile)
			if err == nil {
				t.Cleanup(remote.Close)
				return cmd, remote, wait
			}
			dialErr = err
			select {
			case <-wait:
				t.Fatal("fixture daemon exited before accepting requests")
			case <-time.After(35 * time.Millisecond):
			}
		}
		t.Fatalf("could not connect to fixture daemon: %v", dialErr)
		return nil, nil, nil
	}
	call := func(remote *client.Client, op ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, op, &result)
		shutdown := op.Op == "shutdown" || op.Op == "shutdownAll"
		if err != nil && !(shutdown && errors.Is(err, io.ErrClosedPipe)) {
			t.Fatalf("fixture %s: %v", op.Op, err)
		}
		return result
	}
	waitFor := func(condition func() bool, message string) {
		t.Helper()
		for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
			if condition() {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal(message)
	}
	host := func(pane string) ipc.HostState {
		data, _ := os.ReadFile(filepath.Join(root, ipc.HostProfile(profile, pane).Socket+".state"))
		var status ipc.HostState
		_ = json.Unmarshal(data, &status)
		return status
	}
	if legacy := os.Getenv("OHTTY_RECOVERY_LEGACY"); legacy != "" {
		activeBinary = legacy
		_, migrated, stopped := start()
		entry := call(migrated, ipc.Control{Op: "create", Dir: root, Name: "Legacy recovery", Command: model.Command{Kind: model.Shell}})
		stream, err := migrated.Attach(t.Context(), entry.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Write([]byte("printf 'LEGACY_%s\\n' SNAPSHOT\n")); err != nil {
			t.Fatal(err)
		}
		requirePTYText(t, stream, "LEGACY_SNAPSHOT")
		out, err := exec.Command(binary, "export-terminal-history", "--data-dir", root).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "已导出 1 个分屏") {
			t.Fatalf("legacy export: %v (%s)", err, out)
		}
		call(migrated, ipc.Control{Op: "shutdown"})
		<-stopped
		activeBinary = binary
		_, migrated, stopped = start()
		stream, err = migrated.Attach(t.Context(), entry.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		requirePTYText(t, stream, "LEGACY_SNAPSHOT", "─── ↺ 已恢复")
		call(migrated, ipc.Control{Op: "closeSession", SessionID: entry.SessionID})
		call(migrated, ipc.Control{Op: "shutdownAll"})
		<-stopped
		t.Log("packaged legacy export and cold migration passed")
	}
	first, remote, exited := start()
	created := call(remote, ipc.Control{Op: "create", Dir: root, Name: "Recovery fixture", Command: model.Command{Kind: model.Shell}})
	t.Cleanup(func() {
		state := host(created.PaneID)
		if state.HostPID > 0 && !state.Exited {
			_ = syscall.Kill(state.HostPID, syscall.SIGKILL)
		}
	})
	term, err := remote.Attach(t.Context(), created.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := term.Write([]byte("printf 'OHTTY_%s\\n' LIVE\nsleep 600\n")); err != nil {
		t.Fatal(err)
	}
	historyPath := filepath.Join(root, "terminal-history", ipc.HostProfile(profile, created.PaneID).Socket+".gz")
	waitFor(func() bool {
		_, err := os.Stat(historyPath)
		return err == nil && host(created.PaneID).Command == "sleep 600"
	}, "the active terminal did not save a snapshot and command")
	history, err := os.Stat(historyPath)
	if err != nil || history.Mode().Perm() != 0600 {
		t.Fatalf("saved history permissions were not 0600: %v", err)
	}
	historyDir, err := os.Stat(filepath.Dir(historyPath))
	if err != nil || historyDir.Mode().Perm() != 0700 {
		t.Fatalf("saved history directory permissions were not 0700: %v", err)
	}
	old := host(created.PaneID)
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-remote.Done()
	<-exited
	oldDaemon, remote, exited := start()
	_ = call(remote, ipc.Control{Op: "list"})
	reattached := host(created.PaneID)
	if reattached.Instance != old.Instance || reattached.PID != old.PID || reattached.HostPID != old.HostPID {
		t.Fatalf("daemon crash replaced the process: before %d/%d after %d/%d", old.PID, old.HostPID, reattached.PID, reattached.HostPID)
	}
	if installed != "" {
		if err := unix.RenameatxNp(unix.AT_FDCWD, installed, unix.AT_FDCWD, staged, unix.RENAME_SWAP); err != nil {
			t.Fatalf("swap installed bundle: %v", err)
		}
		if err := oldDaemon.Process.Signal(syscall.Signal(0)); err != nil {
			t.Fatalf("old daemon exited during the bundle swap: %v", err)
		}
		if err := remote.Call(t.Context(), ipc.Control{Op: "list"}, nil); err != nil {
			t.Fatalf("old daemon lost IPC during the bundle swap: %v", err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var replacement *client.Client
	if err := client.RestartDaemon(ctx, profile, remote, func() error {
		<-exited
		if upgrade := os.Getenv("OHTTY_RECOVERY_UPGRADE"); installed == "" && upgrade != "" {
			activeBinary = upgrade
		}
		_, replacement, _ = start()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	remote = replacement
	if got := host(created.PaneID); got.PID != old.PID || got.HostPID != old.HostPID || got.Instance != old.Instance {
		t.Fatalf("graceful daemon restart changed PTY identity from %d/%d to %d/%d", old.PID, old.HostPID, got.PID, got.HostPID)
	}
	if installed != "" {
		t.Logf("same-path upgrade retained pty-host PID %d and shell PID %d", old.HostPID, old.PID)
	}
	term, err = remote.Attach(t.Context(), created.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	requirePTYText(t, term, "OHTTY_LIVE")
	if installed != "" {
		fixture := filepath.Join(root, "signals.py")
		if err := os.WriteFile(fixture, []byte(ptySignalFixture), 0600); err != nil {
			t.Fatal(err)
		}
		signals := call(remote, ipc.Control{Op: "create", Dir: root, Name: "Signal fixture", Command: model.Command{
			Kind: model.Custom, Text: "exec /usr/bin/python3 signals.py",
		}})
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = remote.Call(ctx, ipc.Control{Op: "closeSession", SessionID: signals.SessionID}, nil)
		})
		stream, err := remote.Attach(t.Context(), signals.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		requirePTYText(t, stream, "SIGNAL_FIXTURE_READY")
		if err := stream.Focus(); err != nil {
			t.Fatal(err)
		}
		if err := stream.Resize(ipc.Grid{Cols: 97, Rows: 31}); err != nil {
			t.Fatal(err)
		}
		requireLivePTYMarker(t, stream, "SIZE_97x31")
		if _, err := stream.Write([]byte("\x03")); err != nil {
			t.Fatal(err)
		}
		requireLivePTYMarker(t, stream, "INTERRUPT_RECEIVED")
		t.Log("new pty-host passed SIGWINCH and Ctrl+C to the terminal child")
		call(remote, ipc.Control{Op: "closeSession", SessionID: signals.SessionID})
	}
	if err := syscall.Kill(old.HostPID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool {
		got := host(created.PaneID)
		return got.PID > 0 && got.PID != old.PID
	}, "the daemon did not recreate the interrupted terminal")
	waitForReplacedPTY(t, term)
	stateAfterRecovery := call(remote, ipc.Control{Op: "list"}).State
	if pane := stateAfterRecovery.Session(created.SessionID).Pane(created.PaneID); pane.Status != model.Running {
		t.Fatalf("recovered pane status is %s", pane.Status)
	}
	term, err = remote.Attach(t.Context(), created.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	restored := requirePTYText(t, term, "OHTTY_LIVE", "─── ↺ 已恢复", "sleep 600")
	if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
		renderRestoredPTY(t, evidence, restored)
	}
	if _, err := term.Write([]byte("\x03")); err != nil {
		t.Fatal(err)
	}
	call(remote, ipc.Control{Op: "clearHistory"})
	waitFor(func() bool { _, err := os.Stat(historyPath); return errors.Is(err, os.ErrNotExist) }, "clear retained the snapshot")
	state := call(remote, ipc.Control{Op: "list"}).State
	state.Settings.DisableHistory = true
	call(remote, ipc.Control{Op: "settings", Settings: state.Settings})
	if _, err := term.Write([]byte("printf 'OHTTY_%s\\n' DISABLED\n")); err != nil {
		t.Fatal(err)
	}
	term, err = remote.Attach(t.Context(), created.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	requirePTYText(t, term, "OHTTY_DISABLED")
	time.Sleep(3 * time.Second)
	if _, err := os.Stat(historyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled history wrote a snapshot: %v", err)
	}
	for _, agent := range []struct {
		kind model.CommandKind
		arg  string
	}{{model.Claude, "--resume"}, {model.Codex, "resume"}} {
		session := call(remote, ipc.Control{Op: "create", Dir: root, Name: string(agent.kind), Command: model.Command{Kind: agent.kind}})
		initial := host(session.PaneID)
		t.Cleanup(func() {
			current := host(session.PaneID)
			if strings.Contains(processCommand(current.HostPID), root) {
				_ = syscall.Kill(current.HostPID, syscall.SIGKILL)
			}
		})
		agentID := "12345678-1234-4567-8901-123456789abc"
		state := call(remote, ipc.Control{Op: "list"}).State
		if assigned := state.Session(session.SessionID).Pane(session.PaneID).AgentID; assigned != "" {
			agentID = assigned
		}
		if agent.kind == model.Codex {
			writeCodexFixtureRollout(t, filepath.Join(root, "codex-home"), root, "Fixture recovery", agentID, time.Now())
		}
		call(remote, ipc.Control{Op: "notifyEvent", SessionID: session.SessionID, PaneID: session.PaneID,
			Hook: ipc.HookReport{Agent: agent.kind, AgentID: agentID, Instance: initial.Instance, Reason: model.Done}})
		previous, err := remote.Attach(t.Context(), session.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(initial.HostPID, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		waitFor(func() bool {
			current := host(session.PaneID)
			return current.PID > 0 && current.PID != initial.PID
		}, "Agent process was not recreated")
		waitForReplacedPTY(t, previous)
		previous.Close()
		stream, err := remote.Attach(t.Context(), session.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		requirePTYText(t, stream, "FAKE_AGENT_ARG="+agent.arg, "FAKE_AGENT_ARG="+agentID)
		stream.Close()
		call(remote, ipc.Control{Op: "closeSession", SessionID: session.SessionID})
	}
	final := host(created.PaneID)
	pids := []int{final.HostPID}
	if os.Getenv("OHTTY_MEASURE_HOSTS") != "" {
		reportPTYUsage(t, pids)
		tab, pane := created.TabID, created.PaneID
		for i := 1; i < 20; i++ {
			// Keep all twenty panes in the same terminal tab.
			added := call(remote, ipc.Control{Op: "split", SessionID: created.SessionID, TabID: tab, PaneID: pane, Direction: model.Across})
			pane = added.PaneID
			pid := host(pane).HostPID
			if pid <= 0 {
				t.Fatalf("new pane %d has no host", i)
			}
			t.Cleanup(func() {
				if strings.Contains(processCommand(pid), root) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			})
			pids = append(pids, pid)
		}
		reportPTYUsage(t, pids)
	}
	call(remote, ipc.Control{Op: "shutdownAll"})
	waitFor(func() bool {
		for _, pid := range pids {
			if strings.Contains(processCommand(pid), "pty-host") {
				return false
			}
		}
		return true
	}, "explicit quit left a host running")
}

func waitForReplacedPTY(t *testing.T, stream *client.Stream) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		frame, err := stream.Next(ctx)
		if err != nil {
			t.Fatalf("the previous stream was not ended after host replacement: %v", err)
		}
		if frame.Kind == ipc.StreamEnd {
			return
		}
	}
}

func reportPTYUsage(t *testing.T, pids []int) {
	t.Helper()
	list := make([]string, len(pids))
	for i, pid := range pids {
		list[i] = strconv.Itoa(pid)
	}
	var cpu []float64
	var rss []int
	for sample := 0; sample < 3; sample++ {
		time.Sleep(time.Second)
		output, err := exec.Command("ps", "-p", strings.Join(list, ","), "-o", "rss=,%cpu=").Output()
		if err != nil {
			t.Fatal(err)
		}
		columns := strings.Fields(string(output))
		if len(columns) != 2*len(pids) {
			t.Fatalf("expected %d processes, sampled %d", len(pids), len(columns)/2)
		}
		totalCPU, totalRSS := 0.0, 0
		for i := 0; i < len(columns); i += 2 {
			memory, err := strconv.Atoi(columns[i])
			if err != nil {
				t.Fatal(err)
			}
			usage, err := strconv.ParseFloat(columns[i+1], 64)
			if err != nil {
				t.Fatal(err)
			}
			totalCPU, totalRSS = totalCPU+usage, totalRSS+memory
		}
		cpu, rss = append(cpu, totalCPU), append(rss, totalRSS)
	}
	slices.Sort(cpu)
	slices.Sort(rss)
	t.Logf("pty-host count=%d idle median RSS=%.2f MiB (%.2f MiB/host) CPU=%.1f%% peak CPU=%.1f%%",
		len(pids), float64(rss[1])/1024, float64(rss[1])/1024/float64(len(pids)), cpu[1], cpu[2])
}

const ptySignalFixture = `
import os
import signal
import sys

def resized(*_):
    size = os.get_terminal_size()
    print(f"SIZE_{size.columns}x{size.lines}", flush=True)

def interrupted(*_):
    print("INTERRUPT_RECEIVED", flush=True)
    sys.exit(0)

signal.signal(signal.SIGWINCH, resized)
signal.signal(signal.SIGINT, interrupted)
print("SIGNAL_FIXTURE_READY", flush=True)
while True:
    signal.pause()
`

func requireLivePTYMarker(t *testing.T, stream *client.Stream, marker string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var output strings.Builder
	for {
		frame, err := stream.Next(ctx)
		if err != nil || frame.Kind == ipc.StreamEnd {
			t.Fatalf("terminal ended before %q: %v\n%s", marker, err, &output)
		}
		if frame.Kind == ipc.Output {
			output.Write(frame.Payload)
			if strings.Contains(output.String(), marker) {
				return
			}
		}
	}
}

func stageRecoveryUpgrade(t *testing.T, root string) (installed, staged string) {
	t.Helper()
	previous := os.Getenv("OHTTY_RECOVERY_PREVIOUS_APP")
	next := os.Getenv("OHTTY_RECOVERY_NEXT_APP")
	if previous == "" && next == "" {
		return "", ""
	}
	if previous == "" || next == "" {
		t.Fatal("set both OHTTY_RECOVERY_PREVIOUS_APP and OHTTY_RECOVERY_NEXT_APP")
	}
	installed = filepath.Join(root, "Applications", "ohtty.app")
	staged = filepath.Join(root, "Staged", "ohtty.app")
	for _, app := range []struct{ source, destination string }{
		{previous, installed}, {next, staged},
	} {
		if out, err := exec.Command("/usr/bin/ditto", app.source, app.destination).CombinedOutput(); err != nil {
			t.Fatalf("stage %s: %v: %s", app.source, err, out)
		}
	}
	return installed, staged
}

func requirePTYText(t *testing.T, stream *client.Stream, wanted ...string) string {
	t.Helper()
	return requirePTYTextWithin(t, stream, 5*time.Second, wanted...)
}

func requirePTYTextWithin(t *testing.T, stream *client.Stream, timeout time.Duration, wanted ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	first, err := stream.Next(ctx)
	var start ipc.Start
	if err != nil || ipc.Decode(first.Payload, &start) != nil || !start.Replay {
		t.Fatal("missing terminal replay")
	}
	screen := vt.NewReplayTarget(vt.Options{Cols: start.Grid.Cols, Rows: start.Grid.Rows}, nil)
	missing := wanted
	var output string
	for {
		frame, err := stream.Next(ctx)
		if err != nil {
			t.Fatalf("terminal did not display fixture markers %q: %v\n%s", missing, err, output)
		}
		if frame.Kind == ipc.ReplayChunk {
			if err := screen.WriteReplay(frame.Payload); err != nil {
				t.Fatal(err)
			}
			continue
		}
		switch frame.Kind {
		case ipc.GridResize:
			var grid ipc.Grid
			if ipc.Decode(frame.Payload, &grid) == nil {
				screen.Resize(grid.Cols, grid.Rows)
			}
		case ipc.Output:
			screen.Write(frame.Payload)
		case ipc.StreamEnd:
			t.Fatal("terminal exited before printing fixture markers")
		}
		s := screen.Screen()
		_, rows := s.Size()
		var text strings.Builder
		for i := 0; i < s.ScrollbackLen()+rows; i++ {
			for _, cell := range s.BufferLine(i).Cells {
				if cell.Rune == 0 {
					if cell.Width != 0 {
						text.WriteByte(' ')
					}
				} else {
					text.WriteRune(cell.Rune)
				}
			}
			text.WriteByte('\n')
		}
		missing = nil
		output = text.String()
		for _, marker := range wanted {
			if !strings.Contains(output, marker) {
				missing = append(missing, marker)
			}
		}
		if len(missing) == 0 {
			return output
		}
	}
}

func renderRestoredPTY(t *testing.T, directory, content string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(content), "\n")
	driver := ui.NewDriver(func(c *ui.Context) {
		ui.Column(c, func() {
			for _, line := range lines {
				ui.Text(c, strings.TrimRight(line, " ")).Size(14)
			}
		}, layout.Fill(), layout.Pad(18), layout.Gap(2)).Bg(theme.Hex("#1a1a1a"))
	}, ui.DriverOptions{Width: 960, Height: 420, Theme: theme.Shadcn(theme.Dark())})
	file, err := os.Create(filepath.Join(directory, "restored-pty-grid.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(png.Encode(file, driver.Frame()), file.Close()); err != nil {
		t.Fatal(err)
	}
}

func processCommand(pid int) string {
	data, _ := exec.Command("ps", "-p", fmt.Sprint(pid), "-o", "command=").Output()
	return string(data)
}
