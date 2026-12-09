package daemon

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func openAITestDaemon(t *testing.T, path string) *Daemon {
	t.Helper()
	db, err := store.Open(filepath.Join(path, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Shutdown(t.Context()) })
	return d
}

func TestAIRejectsForgedPane(t *testing.T) {
	source := aiSource{session: "session", pane: "pane", instance: "instance", host: ipc.ProcessIdentity{PID: 42, Birth: 100}}
	lookup := func(pid int) (ipc.ProcessIdentity, bool) {
		switch pid {
		case 43:
			return ipc.ProcessIdentity{PID: 43, Parent: 42, Birth: 120, Name: "claude"}, true
		case 42:
			return ipc.ProcessIdentity{PID: 42, Parent: 1, Birth: 100}, true
		case 50:
			return ipc.ProcessIdentity{PID: 50, Parent: 1, Birth: 90, Name: "codex", SharedCodex: true}, true
		}
		return ipc.ProcessIdentity{}, false
	}
	valid := resolveAIIdentity(43, ipc.AIHint{Session: "session", Pane: "pane"}, []aiSource{source}, lookup)
	if valid.pane != "pane" || valid.name != "Claude" {
		t.Fatalf("valid PTY ancestry was not recognized: %+v", valid)
	}
	spoofed := resolveAIIdentity(50, ipc.AIHint{Session: "session", Pane: "pane"}, []aiSource{source}, lookup)
	if spoofed.pane != "" || !spoofed.sharedCodex {
		t.Fatalf("external process inherited a pane grant or lost shared Codex status: %+v", spoofed)
	}
	source.host.Birth = 102
	reused := resolveAIIdentity(43, ipc.AIHint{}, []aiSource{source}, lookup)
	if reused.pane != "" {
		t.Fatalf("reused PID inherited the original pane: %+v", reused)
	}
}

func TestAIPlainTerminalAndCommandBoundary(t *testing.T) {
	term := &terminal{grid: ipc.Grid{Cols: 80, Rows: 24}}
	term.emulator = newAIEmulator(term)
	term.emulator.Write([]byte("old\r\n\x1b]633;E;printf demo\a\x1b]133;C\a\x1b[31m演示\x1b[0m\r\n\x1b]133;D;7\a\x1b]133;A\a$ \x1b]133;B\a"))
	output, err := term.aiRead(400, "printf demo")
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "演示" || !term.aiTerminal.idle || term.aiTerminal.latest().ExitCode != 7 {
		t.Fatalf("wrong command result: %+v, %+v", output, term.aiTerminal)
	}
	all, err := term.aiRead(400, "")
	if err != nil || !strings.Contains(all.Text, "old\n演示\n$") || strings.Contains(all.Text, "\x1b") {
		t.Fatalf("wrong plain output: %+v, %v", all, err)
	}
}

func TestAIRawIPCPrivilegeBoundary(t *testing.T) {
	dir := t.TempDir()
	profile, err := ipc.NewProfile(filepath.Join(dir, "p"))
	if err != nil {
		t.Fatal(err)
	}
	d := openAITestDaemon(t, dir)
	listener, err := ipc.Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	go d.Serve(listener)
	conn, err := ipc.Dial(t.Context(), profile)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	hello := ipc.AIHello(ipc.AIHint{})
	if _, err := ipc.ClientHandshake(conn, hello); err != nil {
		t.Fatal(err)
	}
	req := ipc.Control{Op: "settings", Settings: model.Settings{AIControl: true}}
	if err := ipc.WriteFrame(conn, ipc.Marshal(ipc.Request, 1, 0, 0, req)); err != nil {
		t.Fatal(err)
	}
	_, _ = ipc.ReadFrame(conn, ipc.MaxFrame)
	if d.State().Settings.AIControl {
		t.Fatal("AI connection modified desktop settings")
	}
}

func TestAIPeerPID(t *testing.T) {
	profile, err := ipc.NewProfile(filepath.Join(t.TempDir(), "p"))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := ipc.Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var dialed net.Conn
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		dialed, _ = ipc.Dial(t.Context(), profile)
	}()
	accepted, err := ln.Accept()
	<-ready
	if err != nil || dialed == nil {
		t.Fatalf("dial or accept failed: %v", err)
	}
	defer accepted.Close()
	defer dialed.Close()
	identity, ok := ipc.CapturePeerProcess(accepted).Current()
	if !ok || identity.PID != os.Getpid() {
		t.Fatalf("accepted process identity: %+v, %t", identity, ok)
	}
	if pid := ipc.ConnectionPID(accepted); pid != os.Getpid() {
		t.Fatalf("peer PID %d, want %d", pid, os.Getpid())
	}
}

func TestAIUnauthenticatedLegacyPeerGetsNoDesktopBroadcast(t *testing.T) {
	d := openAITestDaemon(t, t.TempDir())
	server, untrusted := net.Pipe()
	defer untrusted.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.handle(server, ipc.CapturePeerProcess(server))
	}()
	defer func() { untrusted.Close(); <-done }()
	if _, err := ipc.ClientHandshake(untrusted, ipc.LocalHello()); err != nil {
		t.Fatal(err)
	}
	if err := ipc.WriteFrame(untrusted, ipc.Marshal(ipc.Request, 1, 0, 0, ipc.Control{Op: "list"})); err != nil {
		t.Fatal(err)
	}
	f, err := ipc.ReadFrame(untrusted, ipc.MaxFrame)
	var result ipc.Result
	if err != nil || ipc.Decode(f.Payload, &result) != nil || result.Error == "" || result.State != nil {
		t.Fatalf("unverified legacy connection received a desktop result: %v %s", err, f.Payload)
	}
	if err := d.SetSettings(model.Settings{StartAtLogin: true}); err != nil {
		t.Fatal(err)
	}
	_ = untrusted.SetReadDeadline(time.Now().Add(75 * time.Millisecond))
	if f, err := ipc.ReadFrame(untrusted, ipc.MaxFrame); err == nil {
		t.Fatalf("unverified legacy connection received desktop frame %v", f.Kind)
	}
}

func TestAIDisableClearsAllGrants(t *testing.T) {
	d := openAITestDaemon(t, t.TempDir())
	if result := d.mutate(ipc.Control{Op: "aiSetEnabled", AIControl: new(true)}); result.Error != "" {
		t.Fatal(result.Error)
	}
	d.mu.Lock()
	d.aiWrite.grants = map[string]aiGrant{"session": {}}
	d.aiWrite.external = map[string]bool{"client": true}
	d.mu.Unlock()
	if result := d.mutate(ipc.Control{Op: "aiSetEnabled", AIControl: new(false)}); result.Error != "" {
		t.Fatal(result.Error)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.aiWrite.grants) != 0 || len(d.aiWrite.external) != 0 {
		t.Fatal("authorization survived disabling AI control")
	}
}
