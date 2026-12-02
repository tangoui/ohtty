package permissions

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

func TestNotificationStatusMapping(t *testing.T) {
	for raw, want := range map[int]Status{-1: Unknown, 0: Undetermined, 1: Denied, 2: Allowed, 3: Limited, 4: Limited, 5: Unknown} {
		if got := notificationStatus(raw); got != want {
			t.Errorf("authorization %d = %q, want %q", raw, got, want)
		}
	}
}

func TestAutomationStatusMapping(t *testing.T) {
	for raw, want := range map[int32]Status{0: Allowed, -1743: Denied, -1744: Undetermined, -600: Unknown, -50: Unknown} {
		if got := automationStatus(raw); got != want {
			t.Errorf("Apple Events status %d = %q, want %q", raw, got, want)
		}
	}
}

func TestDiskProbeMapping(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want Status
	}{{nil, Allowed}, {syscall.EPERM, Denied}, {&os.PathError{Op: "open", Path: "fixture", Err: os.ErrPermission}, Denied}, {os.ErrNotExist, Unknown}, {errors.New("other"), Unknown}} {
		if got := diskStatus(tc.err); got != tc.want {
			t.Errorf("probe %v = %q, want %q", tc.err, got, tc.want)
		}
	}
}
