package daemon

import (
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func paneWorking(d *Daemon) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state.Session("s").Pane("p").Working
}

func TestAgentTurnHooksMarkThePaneWorking(t *testing.T) {
	d, _ := hookFixture(t, model.Claude)
	send := func(report ipc.HookReport) {
		t.Helper()
		report.Agent, report.Instance = model.Claude, "i"
		if err := d.receiveHook("s", "p", report); err != nil {
			t.Fatal(err)
		}
	}
	send(ipc.HookReport{Event: "UserPromptSubmit", Prompt: true})
	if !paneWorking(d) {
		t.Fatal("a submitted prompt did not mark the agent working")
	}
	send(ipc.HookReport{Event: "Stop", Reason: model.Done, Summary: "first"})
	if paneWorking(d) || d.Attention().Latest["p"].Reason != model.Done {
		t.Fatal("the finished turn is still working or lost its alert")
	}
	send(ipc.HookReport{Event: "UserPromptSubmit", Prompt: true})
	if !paneWorking(d) {
		t.Fatal("the next prompt did not mark the agent working")
	}
	if got, ok := d.Attention().Latest["p"]; ok {
		t.Fatalf("the previous turn's alert outlived the next prompt: %+v", got)
	}
	send(ipc.HookReport{Event: "PermissionRequest", Reason: model.Approval, ToolUseID: "t1"})
	if paneWorking(d) {
		t.Fatal("an agent waiting for approval should not spin")
	}
	send(ipc.HookReport{Event: "PostToolUse", ClearApproval: true, ToolUseID: "t1"})
	if !paneWorking(d) {
		t.Fatal("an approved tool did not resume the working state")
	}
}

func TestProgramStatusWorkingSpins(t *testing.T) {
	d, term := hookFixture(t, "muse")
	d.handleProgramStatus(term, []programStatus{{"working", "", "muse"}})
	if !paneWorking(d) {
		t.Fatal("OSC 7501 working did not mark the pane working")
	}
	d.handleProgramStatus(term, []programStatus{{"done", "", "muse"}})
	if paneWorking(d) {
		t.Fatal("OSC 7501 done left the pane working")
	}
	d.handleProgramStatus(term, []programStatus{{"working", "", "muse"}})
	d.handleProgramStatus(term, []programStatus{{"idle", "", "muse"}})
	if paneWorking(d) {
		t.Fatal("OSC 7501 idle left the pane working")
	}
}

// Interrupting an agent (Esc) sends no Stop hook. The screen settles the
// state: the busy line disappears and the output goes quiet.
func TestScreenSettlesTheWorkingState(t *testing.T) {
	d, term := hookFixture(t, model.Claude)
	term.emulator = vt.New(vt.Options{Cols: 80, Rows: 10})
	term.emulator.Write([]byte("✻ Cogitating… (3s · esc to interrupt)\r\n❯ "))
	term.lastOutput = time.Now()
	d.scanApproval(term)
	if !paneWorking(d) {
		t.Fatal("the agent's busy line did not mark the pane working")
	}
	term.emulator.Write([]byte("\x1b[2J\x1b[H⎿ Interrupted · What should Claude do instead?\r\n❯ "))
	term.lastOutput = time.Now()
	d.scanApproval(term)
	if !paneWorking(d) {
		t.Fatal("the state settled before the output went quiet")
	}
	term.lastOutput = time.Now().Add(-5 * time.Second)
	d.scanApproval(term)
	if paneWorking(d) {
		t.Fatal("an interrupted, quiet agent kept spinning")
	}

	// A turn known only from hooks, with no busy line ever seen, is left to
	// the hooks: some agents draw no such line while they work.
	if err := d.receiveHook("s", "p", ipc.HookReport{Agent: model.Claude, Instance: "i", Event: "UserPromptSubmit", Prompt: true}); err != nil {
		t.Fatal(err)
	}
	term.lastOutput = time.Now().Add(-5 * time.Second)
	d.scanApproval(term)
	if !paneWorking(d) {
		t.Fatal("a quiet screen ended a turn that never showed a busy line")
	}
}
