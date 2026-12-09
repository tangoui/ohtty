package daemon

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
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

func TestHookQuestionsAndFailuresFromOtherAgents(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	state := model.NewState()
	state.Sessions = []model.Session{{ID: "s", Name: "Fixture", HostID: "local", Dir: dir,
		Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Shell}}}}}
	if err := db.Save(state); err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.state.Sessions[0].Panes[0].Status = model.Running
	d.terminals["p"] = &terminal{sessionID: "s", paneID: "p", instance: "fixture"}
	send := func(report ipc.HookReport) {
		t.Helper()
		report.Instance = "fixture"
		if err := d.receiveHook("s", "p", report); err != nil {
			t.Fatal(err)
		}
	}
	send(ipc.HookReport{Agent: "kimi", Event: "PreToolUse", Reason: model.Answer, ToolUseID: "c1"})
	if got := d.state.Attention.Latest["p"]; got.Reason != model.Answer || got.Source != "kimi" {
		t.Fatalf("question alert %+v", got)
	}
	send(ipc.HookReport{Agent: "kimi", Event: "PostToolUse", ClearApproval: true, ToolUseID: "c1"})
	if got, ok := d.state.Attention.Latest["p"]; ok {
		t.Fatalf("answered question still pending: %+v", got)
	}
	send(ipc.HookReport{Agent: "qwen-code", Event: "StopFailure", Reason: model.Failure, Summary: "loop_detected"})
	if got := d.state.Attention.Latest["p"]; got.Reason != model.Failure || got.Summary != "loop_detected" {
		t.Fatalf("failure alert %+v", got)
	}
}
