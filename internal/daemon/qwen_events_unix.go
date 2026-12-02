//go:build darwin || linux

package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"golang.org/x/sys/unix"
)

func attachQwenEvents(profile ipc.Profile, pane string, config *hostConfig) func() {
	if !config.QwenEvents {
		return func() {}
	}
	dir, err := os.MkdirTemp(profile.Root, "qwen-event-")
	if err != nil {
		return func() {}
	}
	path := filepath.Join(dir, "stream")
	if err := unix.Mkfifo(path, 0600); err != nil {
		_ = os.Remove(dir)
		return func() {}
	}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return func() {}
	}
	pipe := os.NewFile(uintptr(fd), path)
	config.Options.Args = append(config.Options.Args, "--json-file", path)
	config.Options.Env = append(config.Options.Env, "OHTTY_QWEN_MANAGED_RESULT=1")
	session, instance := config.Session, config.Instance
	go func() {
		scanner := bufio.NewScanner(pipe)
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
	}()
	return func() {
		_ = pipe.Close()
		_ = os.RemoveAll(dir)
	}
}
