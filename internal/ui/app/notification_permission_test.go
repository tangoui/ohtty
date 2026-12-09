package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	"github.com/tangoui/tango/sys/notify"
)

func TestNativeNotificationAuthorization(t *testing.T) {
	for _, tc := range []struct {
		status      permissions.Status
		wantID      string
		wantRequest bool
	}{
		{permissions.Undetermined, "", true},
		{permissions.Denied, "", false},
		{permissions.Allowed, "native", true},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "ohtty-notification-requested"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			requested := make(chan struct{}, 2)
			p := notificationAuthorization{
				status:  func(context.Context) permissions.Status { return tc.status },
				request: func() (bool, error) { requested <- struct{}{}; return tc.status == permissions.Allowed, nil },
				marker:  filepath.Join(root, "ohtty-notification-requested.com.ohtty.desktop.daemon"),
			}
			n := nativeNotifier{permission: &p, send: func(notify.Message) (string, error) { return "native", nil }}
			event := model.AttentionEvent{Reason: model.Done}
			for range 2 {
				got, err := n.Send("Workspace", "Done", event, false)
				if err != nil || got != tc.wantID {
					t.Fatalf("Send = %q, %v; want %q", got, err, tc.wantID)
				}
			}
			if tc.wantRequest {
				select {
				case <-requested:
				case <-time.After(time.Second):
					t.Fatal("notification permission was not requested")
				}
			}
			if tc.status == permissions.Undetermined {
				p.mu.Lock()
				pending := p.pending
				p.mu.Unlock()
				if pending != nil {
					<-pending.done
				}
				if _, err := os.Stat(p.marker); err != nil {
					t.Fatal(err)
				}
				if err := p.requestUndetermined(false); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-requested:
				t.Fatal("unexpected extra authorization request")
			default:
			}
		})
	}
}
