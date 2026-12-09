//go:build darwin || linux

package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestCodexProcessStartUsesPTYForegroundDescendant(t *testing.T) {
	const output = `50 20 50 71 ttys009 Wed Dec 2 14:36:22 2026 /bin/zsh
70 50 71 71 ttys009 Wed Dec 2 14:41:18 2026 /usr/bin/node
71 70 71 71 ttys009 Wed Dec 2 14:41:19 2026 /opt/agent with spaces/codex
85 50 85 71 ttys009 Wed Dec 2 14:40:14 2026 /usr/bin/codex
92 20 71 71 ttys010 Wed Dec 2 14:40:18 2026 /usr/bin/codex`
	status := ipc.HostState{PID: 50, ProcessKey: "Wed Dec 2 14:36:22 2026"}
	got := codexProcessStart(output, status)
	want := time.Date(2026, time.December, 2, 14, 41, 19, 0, time.Local)
	if !got.Equal(want) {
		t.Fatalf("foreground Codex start = %s, want %s", got, want)
	}
	if got := codexProcessStart(strings.Replace(output, "14:36:22", "14:37:22", 1), status); !got.IsZero() {
		t.Fatalf("reused PTY root PID matched %s", got)
	}
}
