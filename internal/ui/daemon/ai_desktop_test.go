package daemon

import (
	"os"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

// Each subcommand an agent hook runs may report events, and nothing more.
func TestNotifySubcommandsMayOnlyReportEvents(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"notify", "notify-launch", "notify-chain"} {
		role := verifyDesktopRole(self, ipc.ProcessIdentity{Executable: self, FirstArg: arg})
		if !role.allows("notifyEvent") || role.allows("shutdown") || fixtureRole(arg) != desktopNotify {
			t.Errorf("%s: role %v", arg, role)
		}
	}
}
