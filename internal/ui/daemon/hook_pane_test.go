package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func hookFixture(t *testing.T, kind model.CommandKind) (*Daemon, *terminal) {
	t.Helper()
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Hook tests do not need a background scan of installed agents.
	d, err := openDaemon(db, nil, ipc.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.inventory.close)
	t.Cleanup(d.filesAI.work.Wait)
	d.state.Sessions = []model.Session{{ID: "s", Name: "Fixture", HostID: "local", Dir: root,
		Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Shell}}}}}
	term := &terminal{sessionID: "s", paneID: "p", instance: "i", agentKind: kind}
	d.terminals["p"] = term
	return d, term
}

// TestHookProcessHelper stands in for an agent's hook running in a pane.
func TestHookProcessHelper(t *testing.T) {
	if os.Getenv("OHTTY_TEST_HOOK_HELPER") == "1" {
		time.Sleep(10 * time.Second)
	}
}

func TestHookWithoutEnvironmentFindsItsPane(t *testing.T) {
	d, term := hookFixture(t, "muse")
	host, ok := ipc.LookupProcess(os.Getpid())
	if !ok {
		t.Skip("process lookup is unavailable")
	}
	child := exec.Command(os.Args[0], "-test.run=^TestHookProcessHelper$")
	child.Env = append(os.Environ(), "OHTTY_TEST_HOOK_HELPER=1")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	request := ipc.Control{Op: "notifyExternalEvent", Hook: ipc.HookReport{Agent: "muse", Reason: model.Done}}
	if got := d.notifyFromPane(child.Process.Pid, request); got.Op != "notifyExternalEvent" {
		t.Fatalf("a process outside any pane was routed: %+v", got)
	}
	term.host = &remoteHost{identity: host}
	got := d.notifyFromPane(child.Process.Pid, request)
	if got.Op != "notifyEvent" || got.SessionID != "s" || got.PaneID != "p" || got.Hook.Instance != "i" {
		t.Fatalf("request = %+v", got)
	}
}

func TestClaudeHooksOfOtherAgentsAlertAsThatAgent(t *testing.T) {
	d, term := hookFixture(t, model.Shell)
	term.command.agent = "dsh"
	if err := d.receiveHook("s", "p", ipc.HookReport{Agent: model.Claude, Instance: "i", Reason: model.Done, Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
	if got := d.Attention().Latest["p"]; got.Source != "dsh" || got.Reason != model.Done {
		t.Fatalf("attention = %+v", got)
	}
	d, _ = hookFixture(t, "gemini")
	if err := d.receiveHook("s", "p", ipc.HookReport{Agent: model.Claude, Instance: "i", Reason: model.Done}); err == nil {
		t.Fatal("a Claude report was accepted from a Gemini pane")
	}
}
