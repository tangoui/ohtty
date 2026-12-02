package daemon

import "github.com/tangoui/ohtty/internal/ipc"

func attachQwenEvents(ipc.Profile, string, *hostConfig) func() {
	return func() {}
}
