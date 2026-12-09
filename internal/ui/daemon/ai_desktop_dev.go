//go:build tango_dev

package daemon

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

// An E2E runner may drive the dev daemon it started directly.
// The kernel supplies both the runner identity and the parent relationship.
func isDesktopTestPeer(p ipc.ProcessIdentity) bool {
	return false
}

func devDesktopFixtureRole(p ipc.ProcessIdentity) desktopRole {
	for pid, depth := os.Getppid(), 0; pid > 1 && depth < 4; depth++ {
		ancestor, ok := ipc.LookupProcess(pid)
		if !ok {
			break
		}
		if strings.HasSuffix(filepath.Base(ancestor.Executable), "e2e.test") {
			if ancestor.PID == p.PID && ancestor.Birth == p.Birth {
				return desktopWindow
			}
			if fixtureDescendant(p, ancestor) {
				return fixtureRole(p.FirstArg)
			}
			break
		}
		pid = ancestor.Parent
	}
	return desktopUnknown
}
