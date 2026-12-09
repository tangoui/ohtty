package agenthook

import (
	"context"
	"errors"
	"time"

	"github.com/tangoui/ohtty/internal/core/appenv"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

// TestPayload uses the completion input that each agent's hook normally emits.
func TestPayload(agent string) string {
	switch agent {
	case "codex":
		return "{\"type\":\"agent-turn-complete\",\"last-assistant-message\":\"Test\"}"
	case "cursor":
		return "{\"hook_event_name\":\"stop\",\"status\":\"completed\"}"
	case "gemini":
		return "{\"hook_event_name\":\"AfterAgent\",\"prompt_response\":\"Test\"}"
	case "goose":
		return "{\"event\":\"Stop\",\"last_assistant_message\":\"Test\"}"
	default:
		if _, ok := hookAlerts[agent]; !ok {
			return ""
		}
		return "{\"hook_event_name\":\"Stop\",\"last_assistant_message\":\"Test\"}"
	}
}

func RunTestNotification(agent, payload string, env func(string) (string, bool)) error {
	endpoint := appenv.Value(env, "IPC_ENDPOINT")
	session := appenv.Value(env, "SESSION_ID")
	if endpoint == "" || TestPayload(agent) == "" || payload != TestPayload(agent) {
		return errors.New("invalid hook test")
	}
	report, err := Decode(agent, []byte(payload))
	if err != nil || report.Reason != model.Done {
		return errors.New("invalid hook test payload")
	}
	profile, err := ipc.OpenHookProfile(endpoint)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	remote, err := client.Dial(ctx, profile)
	if err != nil {
		return err
	}
	defer remote.Close()
	return remote.Call(ctx, ipc.Control{Op: "notifyTestEvent", SessionID: session, Hook: report}, nil)
}
