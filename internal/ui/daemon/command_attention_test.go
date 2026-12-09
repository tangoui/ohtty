package daemon

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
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

func TestClaudeScreenRecognizesMenuAndRejectsQuotedHelp(t *testing.T) {
	cases := []struct {
		text string
		want model.Reason
	}{
		{"Which variant?\n ❯ 1. Light\n 2. Dark\nEnter to select · ↑/↓ to navigate · Esc to cancel", model.Answer},
		{"Do you want to proceed?\n ❯ 1. Yes\n 2. Yes, and always allow\n 3. No", model.Approval},
		{"Enter to select · ↑/↓ to navigate · Esc to cancel\nThis is documentation.", ""},
		{"Do you want to run the instructions?\nNo choices are present.", ""},
		{"A manual quotes: Do you want to proceed?\n1. Yes\n2. No", ""},
	}
	for _, test := range cases {
		if got := claudeScreenReason(test.text); got != test.want {
			t.Errorf("screen %q = %q, want %q", test.text, got, test.want)
		}
	}
}

func TestClaudeScreenGuessClearsOnInputAndDoesNotReturnUntilMenuDisappears(t *testing.T) {
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.inventory.close)
	d.state.Sessions = []model.Session{{ID: "s", Name: "Fixture", HostID: "local", Dir: root,
		Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Claude}}}}}
	term := &terminal{sessionID: "s", paneID: "p", agentKind: model.Claude,
		emulator: vt.New(vt.Options{Cols: 80, Rows: 24}), lastOutput: time.Now().Add(-2 * time.Second)}
	d.terminals["p"] = term
	menu := []byte("Choose an option\r\n❯ 1. Light\r\n2. Dark\r\nEnter to select · ↑/↓ to navigate · Esc to cancel")
	write := func(b []byte) { term.output(b); term.lastOutput = time.Now().Add(-2 * time.Second) }
	write(menu)
	d.scanApproval(term)
	if got := d.Attention().Latest["p"]; got.Reason != model.Answer || !got.Guessed {
		t.Fatalf("screen guess was not published: %+v", got)
	}
	key := streamKey{id: 1}
	if err := d.setAttentionFocus(key, term, true, true); err != nil {
		t.Fatal(err)
	}
	d.acknowledgeTerminalInput(key, term)
	if err := d.setAttentionFocus(key, term, false, false); err != nil {
		t.Fatal(err)
	}
	d.scanApproval(term)
	if got := d.Attention().Latest["p"]; got.Reason != "" {
		t.Fatalf("dismissed screen was published again: %+v", got)
	}
	write([]byte("\x1b[2J\x1b[H"))
	d.scanApproval(term)
	write(menu)
	d.scanApproval(term)
	write([]byte("\x1b[2J\x1b[H"))
	d.scanApproval(term)
	if got := d.Attention().Latest["p"]; got.Reason != "" {
		t.Fatalf("disappeared screen remained published: %+v", got)
	}
}

func TestAgentBellAlertsOnlyForAgentsWithoutFreshAttention(t *testing.T) {
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.inventory.close)
	d.state.Sessions = []model.Session{{ID: "s", Name: "Fixture", HostID: "local", Dir: root,
		Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Shell}}}}}
	term := &terminal{sessionID: "s", paneID: "p", agentKind: model.Shell}
	d.terminals["p"] = term
	now := time.Now()
	ring := func(at time.Time) model.AttentionEvent {
		t.Helper()
		d.mu.Lock()
		d.agentBellLocked(term, "s", at)
		d.mu.Unlock()
		return d.Attention().Latest["p"]
	}
	if got := ring(now); got.Reason != "" {
		t.Fatalf("a shell bell raised an alert: %+v", got)
	}
	term.agentKind = "aider"
	if got := ring(now); got.Reason != model.TerminalNotice || got.Source != "aider" || got.Summary == "" {
		t.Fatalf("agent bell = %+v", got)
	}
	d.mu.Lock()
	_ = d.publishAttentionLocked(model.AttentionEvent{SessionID: "s", PaneID: "p", Reason: model.Approval, Summary: "Bash", At: now})
	d.mu.Unlock()
	if got := ring(now.Add(time.Minute)); got.Reason != model.Approval {
		t.Fatalf("bell replaced a pending approval: %+v", got)
	}
	term.ssh = true
	d.mu.Lock()
	_ = d.publishAttentionLocked(model.AttentionEvent{SessionID: "s", PaneID: "p", Reason: model.Done, At: now})
	d.mu.Unlock()
	if got := ring(now.Add(time.Hour)); got.Reason != model.Done {
		t.Fatalf("a bell over ssh raised an alert: %+v", got)
	}
}

func TestBackgroundCodexBellReportsCompletionAfterComposerReturns(t *testing.T) {
	for _, tc := range []struct {
		name, redraw string
		want         model.Reason
	}{
		{"completed", "› \x1b[2mAsk Codex to do anything\x1b[0m\x1b[1;3H", model.Done},
		{"approval", "Would you like to run the following command?\r\n1. Yes, proceed (y)\r\n2. No, tell Codex what to do differently (esc)", model.TerminalNotice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			db, err := store.Open(filepath.Join(root, "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			state := model.NewState()
			state.Sessions = []model.Session{{ID: "s", Name: "Fixture", Dir: root, HostID: "local",
				Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Codex}}}}}
			term := &terminal{sessionID: "s", paneID: "p", agentKind: model.Codex,
				emulator: vt.New(vt.Options{Cols: 80, Rows: 12}), lastOutput: time.Now()}
			d := &Daemon{store: db, state: state, terminals: map[string]*terminal{"p": term}}
			term.emulator.Write([]byte("Working (esc to interrupt)"))
			d.agentBellLocked(term, "s", time.Now().Add(-time.Second))
			term.emulator.Write([]byte("\x1b[2J\x1b[H" + tc.redraw))
			d.scanApproval(term)
			if got := d.Attention().Latest["p"]; got.Reason != tc.want || !got.Unread || got.Source != "codex" {
				t.Fatalf("background Codex alert = %+v, want unread %s", got, tc.want)
			}
		})
	}
}

func idleApprovalFixture() (*Daemon, *terminal) {
	term := &terminal{sessionID: "s", paneID: "p", agentKind: model.Claude, emulator: vt.New(vt.Options{Cols: 160, Rows: 48}), lastOutput: time.Now().Add(-time.Hour)}
	d := &Daemon{terminals: map[string]*terminal{"p": term}}
	d.state.Sessions = []model.Session{{ID: "s", Panes: []model.Pane{{ID: "p"}}}}
	return d, term
}
func BenchmarkIdleApprovalScan(b *testing.B) {
	d, term := idleApprovalFixture()
	d.scanApproval(term)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.scanApproval(term)
	}
}
func TestIdleApprovalScanAllocations(t *testing.T) {
	d, term := idleApprovalFixture()
	if n := testing.AllocsPerRun(10, func() { d.scanApproval(term) }); n > 1 {
		t.Fatalf("unchanged screen allocated %.0f times", n)
	}
}
