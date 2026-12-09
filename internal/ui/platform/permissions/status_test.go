package permissions

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/tangoui/ohtty/internal/core/platform/permissions"
)

func TestNotificationStatusMapping(t *testing.T) {
	for raw, want := range map[int]permissions.Status{-1: permissions.Unknown, 0: permissions.Undetermined, 1: permissions.Denied, 2: permissions.Allowed, 3: permissions.Limited, 4: permissions.Limited, 5: permissions.Unknown} {
		if got := notificationStatus(raw); got != want {
			t.Errorf("authorization %d = %q, want %q", raw, got, want)
		}
	}
}

func TestAutomationStatusMapping(t *testing.T) {
	for raw, want := range map[int32]permissions.Status{0: permissions.Allowed, -1743: permissions.Denied, -1744: permissions.Undetermined, -600: permissions.Unknown, -50: permissions.Unknown} {
		if got := automationStatus(raw); got != want {
			t.Errorf("Apple Events status %d = %q, want %q", raw, got, want)
		}
	}
}

func TestDiskProbeMapping(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want permissions.Status
	}{{nil, permissions.Allowed}, {syscall.EPERM, permissions.Denied}, {&os.PathError{Op: "open", Path: "fixture", Err: os.ErrPermission}, permissions.Denied}, {os.ErrNotExist, permissions.Unknown}, {errors.New("other"), permissions.Unknown}} {
		if got := diskStatus(tc.err); got != tc.want {
			t.Errorf("probe %v = %q, want %q", tc.err, got, tc.want)
		}
	}
}
