package daemon

import (
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func foregroundCodexStartedAt(ipc.HostState) time.Time { return time.Time{} }
