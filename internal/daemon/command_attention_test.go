package daemon

import (
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func TestCommandAttentionThresholds(t *testing.T) {
	t0 := time.Unix(100, 0)
	for _, tc := range []struct {
		line     string
		code     int
		duration time.Duration
		want     model.Reason
	}{
		{"sleep 10", 0, 10 * time.Second, model.Done},
		{"false", 1, time.Second, ""},
		{"sleep 3; false", 1, 3 * time.Second, model.Failure},
		{"codex", 0, 10 * time.Minute, ""},
	} {
		var tracker commandTracker
		tracker.observe(vt.Event{Kind: vt.EventCommandLine, CommandLine: tc.line}, t0, model.NotificationSettings{})
		tracker.observe(vt.Event{Kind: vt.EventCommandStart}, t0, model.NotificationSettings{})
		got := tracker.observe(vt.Event{Kind: vt.EventCommandEnd, HasExitCode: true, ExitCode: tc.code}, t0.Add(tc.duration), model.NotificationSettings{})
		if got.Reason != tc.want {
			t.Errorf("%q: got %s, want %s", tc.line, got.Reason, tc.want)
		}
	}
}

func TestApprovalScreenRequiresChoices(t *testing.T) {
	title := "Would you like to run the following command?"
	if approvalScreen(title+"\nA help article quotes this wording.", nil) {
		t.Fatal("isolated title matched")
	}
	if !approvalScreen(title+"\n\n  1. Yes, proceed (y)\n  2. No, tell Codex what to do differently (esc)", nil) {
		t.Fatal("approval screen did not match")
	}
	if !approvalScreen("确认执行这个命令？\n1. 确认继续\n2. 取消", []string{"确认执行这个命令？"}) {
		t.Fatal("custom pattern did not match")
	}
}
