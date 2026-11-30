package agenthook

import (
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/model"
)

func TestAgentPayloads(t *testing.T) {
	for _, tc := range []struct {
		agent, input string
		reason       model.Reason
		id           string
	}{
		{"claude", `{"hook_event_name":"Notification","notification_type":"permission_prompt","message":"Permit?","session_id":"one"}`, model.Approval, "one"},
		{"claude", `{"hook_event_name":"Notification","notification_type":"idle_prompt","message":"Which option?","session_id":"two"}`, model.Answer, "two"},
		{"codex", `{"type":"agent-turn-complete","thread-id":"three","turn-id":"4","last-assistant-message":"Done"}`, model.Done, "three"},
		{"codex", `{"hook_event_name":"PermissionRequest","session_id":"four","tool_name":"Bash","tool_input":{"command":"true"}}`, model.Approval, "four"},
	} {
		e, err := Decode(tc.agent, []byte(tc.input))
		if err != nil || e.Reason != tc.reason || e.AgentID != tc.id {
			t.Errorf("%+v %v", e, err)
		}
	}
}

func TestMissingOrUnavailableDaemonIsSilent(t *testing.T) {
	start := time.Now()
	Run([]string{"claude"}, strings.NewReader("bad"), func(string) string { return "" })
	if time.Since(start) > 200*time.Millisecond {
		t.Fatal("missing environment blocked")
	}
	env := map[string]string{"OHSSH_IPC_ENDPOINT": t.TempDir(), "OHSSH_PANE_INSTANCE": "i", "OHSSH_PANE_ID": "p", "OHSSH_SESSION_ID": "s"}
	start = time.Now()
	Run([]string{"claude"}, strings.NewReader(`{"hook_event_name":"Stop","session_id":"id"}`), func(k string) string { return env[k] })
	if time.Since(start) > 200*time.Millisecond {
		t.Fatal("socket failure exceeded 200 ms")
	}
}
