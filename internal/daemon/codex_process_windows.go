package daemon

import (
	"time"

	"github.com/tangoui/ohtty/internal/ipc"
)

func foregroundCodexStartedAt(ipc.HostState) time.Time { return time.Time{} }
