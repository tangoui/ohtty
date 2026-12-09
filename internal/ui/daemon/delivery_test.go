package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

type testNotifier struct {
	sent    chan model.AttentionEvent
	removed chan string
	labels  chan [2]string
}

func (n testNotifier) Send(title, subtitle string, e model.AttentionEvent, _ bool) (string, error) {
	if n.labels != nil {
		n.labels <- [2]string{title, subtitle}
	}
	n.sent <- e
	return "system-1", nil
}
func (n testNotifier) Remove(id string) error { n.removed <- id; return nil }

type unavailableNotifier struct{ err error }

func (n unavailableNotifier) Send(string, string, model.AttentionEvent, bool) (string, error) {
	return "", n.err
}
func (unavailableNotifier) Remove(string) error { return nil }

func TestUnavailableNativeNotification(t *testing.T) {
	for _, tc := range []struct {
		name    string
		source  string
		reason  model.Reason
		sendErr error
		muted   bool
		want    bool
	}{
		{name: "completion", source: "codex", reason: model.Done, want: true},
		{name: "approval", source: "claude", reason: model.Approval, want: true},
		{name: "answer and send error", source: "claude", reason: model.Answer, sendErr: errors.New("send failed"), want: true},
		{name: "shell", source: "shell", reason: model.Done},
		{name: "muted", source: "codex", reason: model.Done, muted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			db, _ := store.Open(filepath.Join(dir, "state.json"))
			s := model.NewState()
			s.Settings.Notifications.Disabled = tc.muted
			s.Sessions = []model.Session{{ID: "s", Name: "Demo", HostID: "local", Dir: dir, Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Exited, Command: model.Command{Kind: model.Shell}}}}}
			if err := db.Save(s); err != nil {
				t.Fatal(err)
			}
			d, err := Open(db, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Shutdown(t.Context())
			event := model.AttentionEvent{SessionID: "s", PaneID: "p", Reason: tc.reason, Source: tc.source}
			if err := d.publishAttention(event); err != nil {
				t.Fatal(err)
			}
			before := d.Attention()
			if !d.deliverOne(unavailableNotifier{tc.sendErr}) || d.deliverOne(unavailableNotifier{tc.sendErr}) {
				t.Fatal("delivery must be attempted exactly once")
			}
			after := d.Attention()
			got := after.Latest["p"]
			if got.NotificationFallback != tc.want || got.DeliveredID != "" || !got.Unread || got.Sequence != before.Sequence || (after.Revision > before.Revision) != tc.want {
				t.Fatalf("unexpected delivery state: %+v (revision %d -> %d)", got, before.Revision, after.Revision)
			}
		})
	}
}

func TestNotificationReadWithdrawal(t *testing.T) {
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "state.json"))
	s := model.NewState()
	s.Sessions = []model.Session{{ID: "s", Name: "Demo", HostID: "local", Dir: dir, Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Exited, Command: model.Command{Kind: model.Shell}}}}}
	if err := db.Save(s); err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown(context.Background())
	n := testNotifier{sent: make(chan model.AttentionEvent, 1), removed: make(chan string, 1)}
	go d.RunNotifications(n)
	if err := d.publishAttention(model.AttentionEvent{SessionID: "s", PaneID: "p", Reason: model.Approval}); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-n.sent:
		if e.Sequence != 1 {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("notification not sent")
	}
	if err := d.readAttention("p", 1); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-n.removed:
		if id != "system-1" {
			t.Fatal(id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("notification not withdrawn")
	}
}

func TestNotificationUsesLanguageAtDelivery(t *testing.T) {
	host := model.TerminalHost{BundleID: "com.apple.Terminal", TTY: "/dev/ttys003"}
	d := &Daemon{hosted: true, state: model.NewState()}
	d.state.Settings.Language = i18n.Chinese
	if err := d.receiveExternalHook(ipc.HookReport{
		Agent: model.Codex, AgentID: "0184aae7-fae2-4a24-9b04-85afe3ab7052",
		TurnID: "turn", Reason: model.Done, TerminalHost: host, Summary: "保留 {source}",
	}); err != nil {
		t.Fatal(err)
	}
	d.state.Settings.Language = i18n.English
	n := testNotifier{sent: make(chan model.AttentionEvent, 1), labels: make(chan [2]string, 1)}
	if !d.deliverOne(n) {
		t.Fatal("notification not delivered")
	}
	if got := <-n.labels; got != [2]string{"External terminal · codex", "Completed"} {
		t.Fatalf("notification labels = %q", got)
	}
	if got := (<-n.sent).Summary; got != "保留 {source}" {
		t.Fatalf("notification summary = %q", got)
	}
}

func TestTerminalReplyDoesNotReadBackgroundNotification(t *testing.T) {
	dir, err := os.MkdirTemp("", "oh-attn-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown(t.Context())
	profile, err := ipc.NewProfile(dir)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := ipc.Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	go d.Serve(listener)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	remote, err := client.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	result := d.mutate(ipc.Control{Op: "create", Name: "Demo", Dir: dir, Command: model.Command{Kind: model.Shell}})
	if result.Error != "" {
		t.Fatal(result.Error)
	}
	err = d.publishAttention(model.AttentionEvent{SessionID: result.SessionID, PaneID: result.PaneID, Reason: model.Done, Source: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	n := testNotifier{sent: make(chan model.AttentionEvent, 1), removed: make(chan string, 1)}
	d.deliverOne(n)
	// Cursor-position replies travel through the same IPC input path as keystrokes.
	stream, err := remote.Attach(ctx, result.PaneID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := stream.Write([]byte("\x1b[12;34R")); err != nil {
		t.Fatal(err)
	}
	if err := remote.Call(ctx, ipc.Control{Op: "list"}, nil); err != nil {
		t.Fatal(err)
	}
	d.deliverOne(n)
	got := d.Attention().Latest[result.PaneID]
	if !got.Unread || got.DeliveredID != "system-1" || len(n.removed) != 0 {
		t.Fatalf("terminal reply withdrew unread notification: %+v", got)
	}
	stream.ReportAttentionFocus(true, false)
	if err := remote.Call(ctx, ipc.Control{Op: "list"}, nil); err != nil {
		t.Fatal(err)
	}
	d.deliverOne(n)
	if got := d.Attention().Latest[result.PaneID]; got.Unread || got.DeliveredID != "" {
		t.Fatalf("viewing the pane did not read the notification: %+v", got)
	}
	select {
	case id := <-n.removed:
		if id != "system-1" {
			t.Fatalf("withdrew %s, want system-1", id)
		}
	default:
		t.Fatal("viewing the pane did not withdraw the delivered notification")
	}
}

func TestExternalNotificationDeliverySettings(t *testing.T) {
	orca := model.TerminalHost{BundleID: model.OrcaBundleID, OrcaTerminal: "term_fixture"}
	terminal := model.TerminalHost{BundleID: "com.apple.Terminal", TTY: "/dev/ttys003"}
	for _, tc := range []struct {
		name     string
		host     model.TerminalHost
		settings model.NotificationSettings
		want     bool
	}{
		{name: "external enabled by default", host: terminal, want: true},
		{name: "external disabled", host: terminal, settings: model.NotificationSettings{ExternalDisabled: true}},
		{name: "Orca deduplicated by default", host: orca},
		{name: "Orca duplicates enabled", host: orca, settings: model.NotificationSettings{RepeatHostAlerts: true}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Daemon{hosted: true, state: model.NewState()}
			d.state.Settings.Notifications = tc.settings
			if err := d.receiveExternalHook(ipc.HookReport{Agent: model.Codex, AgentID: "0184aae7-fae2-4a24-9b04-85afe3ab7052",
				TurnID: "turn", Reason: model.Done, TerminalHost: tc.host}); err != nil {
				t.Fatal(err)
			}
			n := testNotifier{sent: make(chan model.AttentionEvent, 1)}
			d.deliverOne(n)
			select {
			case event := <-n.sent:
				if !tc.want || event.SessionID != "" || event.PaneID != "" || event.TerminalHost != tc.host {
					t.Fatalf("unexpected external notification: %+v", event)
				}
			default:
				if tc.want {
					t.Fatal("external notification was not delivered")
				}
			}
		})
	}
}
