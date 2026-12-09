package daemon

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func TestAIPermissionMatrix(t *testing.T) {
	for _, tc := range []struct {
		name       string
		conditions aiPermission
		want       aiDecision
	}{
		{"same session", aiPermission{sameSession: true}, aiAllow},
		{"same session asks", aiPermission{sameSession: true, confirmSame: true}, aiConfirmOnce},
		{"cross session", aiPermission{}, aiConfirmSession},
		{"cross session denied", aiPermission{denyCross: true}, aiDeny},
		{"cross session grant", aiPermission{granted: true}, aiAllow},
		{"external", aiPermission{external: true}, aiDeny},
		{"external grant", aiPermission{external: true, granted: true}, aiAllow},
		{"production despite grant", aiPermission{granted: true, highRisk: true}, aiConfirmOnce},
		{"external production without grant", aiPermission{external: true, highRisk: true}, aiDeny},
		{"close", aiPermission{sameSession: true, highRisk: true}, aiConfirmOnce},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := authorizeAI(tc.conditions); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAICommandInputRequiresCleanPromptAndOneReservation(t *testing.T) {
	local, remote := net.Pipe()
	defer remote.Close()
	peer := ipc.NewPeer(local)
	defer peer.Close()
	key := streamKey{peer: peer, id: 1}
	term := &terminal{
		grid:       ipc.Grid{Cols: 80, Rows: 24},
		inputQueue: make(chan []byte, 8),
		streams:    map[streamKey]viewport{key: {}},
		owner:      key,
	}
	term.emulator = newAIEmulator(term)
	term.output([]byte("\x1b]133;B\a"))
	if err := term.input(peer, 1, []byte("partial")); err != nil {
		t.Fatal(err)
	}
	<-term.inputQueue
	term.aiTerminal.lastUserInput = time.Now().Add(-4 * time.Second)
	if _, code := term.enqueueAI([]byte("printf demo\r"), "printf demo"); code != "terminal_busy" {
		t.Fatalf("partially typed input admitted command: %q", code)
	}
	term.output([]byte("\x1b]133;B\a"))
	if _, code := term.enqueueAI([]byte("printf demo\r"), "printf demo"); code != "terminal_busy" {
		t.Fatalf("late prompt admitted command over pending user input: %q", code)
	}
	if err := term.input(peer, 1, []byte("\r")); err != nil {
		t.Fatal(err)
	}
	<-term.inputQueue
	term.output([]byte("\x1b]633;E;partial\a\x1b]133;C\a\x1b]133;D;0\a\x1b]133;B\a"))
	term.aiTerminal.lastUserInput = time.Now().Add(-4 * time.Second)
	id, code := term.enqueueAI([]byte("printf demo\r"), "printf demo")
	if code != "" || id == 0 || !bytes.Equal(<-term.inputQueue, []byte("printf demo\r")) {
		t.Fatalf("clean prompt didn't admit command (%d, %q)", id, code)
	}
	if _, code := term.enqueueAI([]byte("another\r"), "another"); code != "terminal_busy" {
		t.Fatalf("second write admitted at a reserved prompt: %q", code)
	}
	term.output([]byte("\x1b]633;E;printf demo\a\x1b]133;C\aoutput\r\n\x1b]133;D;7\a"))
	cmd := term.aiTerminal.latest()
	if cmd.ID != id || cmd.ExitCode != 7 || !cmd.HasExitCode {
		t.Fatalf("OSC events attributed to wrong command: %+v", cmd)
	}
}

func TestAIKeysRejectEmbeddedControlSequences(t *testing.T) {
	if _, err := aiKeyBytes("x\x1b", nil); err == nil {
		t.Fatal("unmapped control byte")
	}
	got, err := aiKeyBytes("", []string{"Up", "Ctrl+C", "Enter"})
	if want := []byte("\x1b[A\x03\r"); err != nil || !reflect.DeepEqual(want, got) {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestAIAuditUTCRetention(t *testing.T) {
	root := t.TempDir()
	var log aiAudit
	now := time.Date(2026, 12, 2, 23, 59, 0, 0, time.UTC)
	for day := 8; day >= 0; day-- {
		log.log(root, ipc.AIAuditEntry{At: now.AddDate(0, 0, -day), Source: "fixture", Tool: "read_terminal", Bytes: day})
	}
	result := log.recent(root, now)
	if len(result) != 7 || result[0].Bytes != 0 || result[6].Bytes != 6 {
		t.Fatalf("retained audit: %+v", result)
	}
	entries, err := os.ReadDir(filepath.Join(root, "ai-audit"))
	if err != nil || len(entries) != 7 {
		t.Fatalf("audit files: %v %v", entries, err)
	}
}

func TestAIApprovalsOnSamePaneHaveIndependentAttention(t *testing.T) {
	d := openAITestDaemon(t, t.TempDir())
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state.Sessions = []model.Session{{ID: "session", Name: "Fixture", HostID: "local", Dir: d.store.Directory(),
		Panes: []model.Pane{{ID: "pane", Command: model.Command{Kind: model.Shell}, Status: model.Exited}}, Root: &model.Node{PaneID: "pane"}}}
	p := aiPrincipal{id: "source", name: "Fixture"}
	target := aiTarget{session: "session", pane: "pane"}
	first, err := d.newAIApprovalLocked(p, target, "run_command", aiConfirmOnce, "", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.newAIApprovalLocked(p, target, "send_keys", aiConfirmOnce, "", "")
	if err != nil {
		t.Fatal(err)
	}
	d.resolveAIApprovalLocked(first, "deny")
	if _, ok := d.state.Attention.Latest[second.card.ID]; !ok || len(d.state.Attention.Latest) != 1 || len(d.aiWrite.pending) != 1 {
		t.Fatalf("resolved one request and lost another: %+v", d.state.Attention)
	}
}

func TestAIProductionSSHTargetRequiresEveryWriteApproval(t *testing.T) {
	d := openAITestDaemon(t, t.TempDir())
	d.mu.Lock()
	defer d.mu.Unlock()
	term := &terminal{aiTerminal: aiTerminalState{idle: true}}
	d.terminals["pane"] = term
	defer delete(d.terminals, "pane")
	d.state.SSHHosts = []model.SSHHost{{ID: "fixture-host", Name: "Production fixture", Production: true}}
	d.state.Sessions = []model.Session{{ID: "session", Name: "Fixture", ActiveTab: "tab", Tabs: []model.Tab{{
		ID: "tab", Kind: model.SSHTab, HostID: "fixture-host", Panes: []model.Pane{{
			ID: "pane", CurrentDir: "/fixture", CurrentDirRemote: true, Command: model.Command{Kind: model.Shell},
		}},
	}}}}
	principal := aiPrincipal{aiSource: aiSource{session: "session", pane: "pane"}}
	for _, tool := range []string{"run_command", "send_keys", "split_pane", "open_tab"} {
		target, response := d.aiResolveTargetLocked(principal, tool, aiWriteArgs{Pane: "pane"})
		if response.Code != "" || target.production != "Production fixture" || target.directory != "/fixture" {
			t.Fatalf("%s lost SSH binding: %+v %+v", tool, target, response)
		}
		for attempt := 0; attempt < 2; attempt++ {
			decision := authorizeAI(d.aiWritePermissionLocked(principal, target, "fixture", tool, true))
			if decision != aiConfirmOnce {
				t.Fatalf("%s attempt %d: expected one-time approval, got %v", tool, attempt, decision)
			}
		}
	}
}
