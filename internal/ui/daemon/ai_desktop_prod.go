//go:build !tango_dev

package daemon

import "github.com/tangoui/ohtty/internal/core/ipc"

func isDesktopTestPeer(ipc.ProcessIdentity) bool { return false }

func devDesktopFixtureRole(ipc.ProcessIdentity) desktopRole { return desktopUnknown }
