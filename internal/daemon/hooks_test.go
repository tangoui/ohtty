package daemon

import (
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

func TestHookDuplicateAcrossClaudeSources(t *testing.T) {
	now := time.Now()
	var recent hookDedup
	report := ipc.HookReport{Agent: model.Claude, AgentID: "session", Event: "Stop", Reason: model.Done, Summary: "done"}
	if recent.duplicate(report, now) {
		t.Fatal("first report was dropped")
	}
	report.Origin = "launch"
	if !recent.duplicate(report, now.Add(time.Second)) {
		t.Fatal("the launch report duplicated the global report")
	}
	if recent.duplicate(report, now.Add(1200*time.Millisecond)) {
		t.Fatal("identical next response was dropped")
	}
}

func TestCodexTurnCompletionDoesNotSuppressApproval(t *testing.T) {
	now := time.Now()
	var recent hookDedup
	report := ipc.HookReport{Agent: model.Codex, AgentID: "session", TurnID: "turn", Reason: model.Approval, ToolUseID: "call", Event: "PermissionRequest"}
	if recent.duplicate(report, now) {
		t.Fatal("approval was dropped")
	}
	report.Reason, report.Event = model.Done, "Stop"
	if recent.duplicate(report, now.Add(time.Second)) {
		t.Fatal("completion was dropped")
	}
	report.Origin, report.Event, report.ToolUseID = "notify", "notify", ""
	if !recent.duplicate(report, now.Add(2*time.Second)) {
		t.Fatal("legacy notify duplicated the Stop event")
	}
}

func TestExternalHookDeliveryDoesNotInventAPane(t *testing.T) {
	d := &Daemon{hosted: true, stopping: make(chan struct{}), deliveryWake: make(chan struct{}, 1),
		state: model.NewState()}
	report := ipc.HookReport{Agent: model.Codex, AgentID: "0184aae7-fae2-4a24-9b04-85afe3ab7052",
		Reason: model.Done, TurnID: "turn", Summary: "fixture"}
	if err := d.receiveExternalHook(report); err != nil {
		t.Fatal(err)
	}
	if err := d.receiveExternalHook(report); err != nil {
		t.Fatal(err)
	}
	if len(d.externalNotices) != 1 || d.externalNotices[0].PaneID != "" || len(d.state.Attention.Latest) != 0 {
		t.Fatalf("external event was duplicated or attributed to a pane: %+v", d.externalNotices)
	}
}
