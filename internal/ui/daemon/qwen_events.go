package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

// readQwenEvents reports the session and each completed turn from the JSON
// events Qwen Code writes with --json-file, until stream ends.
func readQwenEvents(stream io.Reader, profile ipc.Profile, pane, session, instance string) {
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 16<<10), 2<<20)
	for scanner.Scan() {
		var event struct {
			Type, Subtype, UUID string
			SessionID           string `json:"session_id"`
			Result              string
			IsError             bool `json:"is_error"`
		}
		if json.Unmarshal(scanner.Bytes(), &event) != nil || !agent.ValidSessionID("qwen-code", event.SessionID) {
			continue
		}
		report := ipc.HookReport{Agent: "qwen-code", AgentID: event.SessionID, Instance: instance, Origin: "launch", Event: event.Type}
		switch {
		case event.Type == "system" && (event.Subtype == "session_start" || event.Subtype == "init"):
			report.Identity = true
		case event.Type == "result" && !event.IsError:
			report.Reason, report.Summary, report.TurnID = model.Done, model.SafeSummary(event.Result), event.UUID
		default:
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 220*time.Millisecond)
		if remote, err := client.Dial(ctx, profile); err == nil {
			_ = remote.Call(ctx, ipc.Control{Op: "notifyEvent", SessionID: session, PaneID: pane, Hook: report}, nil)
			remote.Close()
		}
		cancel()
	}
}
