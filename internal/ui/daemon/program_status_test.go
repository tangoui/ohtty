package daemon

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func TestStatusScannerFindsSequencesAcrossReads(t *testing.T) {
	var s statusScanner
	statuses, probed := s.scan([]byte("text\x1b]7501;?\x1b\\more\x1b]75"))
	if !probed || len(statuses) != 0 {
		t.Fatalf("first read = %v, %v", statuses, probed)
	}
	statuses, _ = s.scan([]byte("01;state=blocked:kind=permission:app=muse\x1b"))
	if len(statuses) != 0 {
		t.Fatalf("an unfinished sequence was reported: %v", statuses)
	}
	statuses, _ = s.scan([]byte("\\\x1b]7501;state=working:app=muse:id=sub\a\x1b]7501;state=done:app=dsh-tui:msg=ZG9uZQ==\a"))
	want := []programStatus{{"blocked", "permission", "muse"}, {"done", "", "dsh-tui"}}
	if len(statuses) != len(want) || statuses[0] != want[0] || statuses[1] != want[1] {
		t.Fatalf("statuses = %v", statuses)
	}
	if statuses, probed := s.scan([]byte("plain output")); len(statuses) != 0 || probed || len(s.pending) != 0 {
		t.Fatalf("plain output = %v, %v, pending %q", statuses, probed, s.pending)
	}
}

func TestProgramStatusRaisesAndClearsAlerts(t *testing.T) {
	d, term := hookFixture(t, "muse")
	d.handleProgramStatus(term, []programStatus{{"blocked", "permission", "muse"}})
	if got := d.Attention().Latest["p"]; got.Reason != model.Approval || got.Source != "muse" {
		t.Fatalf("approval = %+v", got)
	}
	d.handleProgramStatus(term, []programStatus{{"working", "", "muse"}})
	if got := d.Attention().Latest["p"]; got.Reason != "" {
		t.Fatalf("working did not clear the approval: %+v", got)
	}
	d.handleProgramStatus(term, []programStatus{{"blocked", "question", "muse"}})
	if got := d.Attention().Latest["p"]; got.Reason != model.Answer {
		t.Fatalf("question = %+v", got)
	}
	d.handleProgramStatus(term, []programStatus{{"done", "", "muse"}})
	if got := d.Attention().Latest["p"]; got.Reason != model.Done {
		t.Fatalf("done = %+v", got)
	}
	// The Done of the same turn from the agent's Claude hooks is not repeated.
	before := d.Attention().Latest["p"]
	if err := d.receiveHook("s", "p", ipc.HookReport{Agent: "muse", Instance: "i", Reason: model.Done, Summary: "x"}); err != nil {
		t.Fatal(err)
	}
	if got := d.Attention().Latest["p"]; got.Summary != before.Summary || !got.At.Equal(before.At) {
		t.Fatalf("hook repeated the alert: %+v", got)
	}

	// Agents whose hooks ohtty installs report only through them.
	d, term = hookFixture(t, model.Claude)
	d.handleProgramStatus(term, []programStatus{{"done", "", "claude"}})
	if got := d.Attention().Latest["p"]; got.Reason != "" {
		t.Fatalf("OSC 7501 alerted for Claude: %+v", got)
	}
}

func TestTerminalAnswersStatusQuery(t *testing.T) {
	term := &terminal{}
	term.emulator = newAIEmulator(term)
	term.inputQueue = make(chan []byte, 4)
	term.streams = map[streamKey]viewport{}
	term.output([]byte("\x1b]7501;?\x1b\\"))
	select {
	case reply := <-term.inputQueue:
		if string(reply) != statusReply {
			t.Fatalf("reply = %q", reply)
		}
	default:
		t.Fatal("the status query was not answered")
	}
	term.host = &remoteHost{}
	term.output([]byte("\x1b]7501;?\a"))
	if len(term.inputQueue) != 0 {
		t.Fatal("a proxied terminal answered for its host")
	}
}
