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
		{"claude", `{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","tool_use_id":"q","session_id":"three"}`, model.Answer, "three"},
		{"claude", `{"hook_event_name":"PermissionRequest","tool_name":"Bash","session_id":"four"}`, model.Approval, "four"},
		{"codex", `{"type":"agent-turn-complete","thread-id":"three","turn-id":"4","last-assistant-message":"Done"}`, model.Done, "three"},
		{"codex", `{"hook_event_name":"PermissionRequest","session_id":"four","tool_name":"Bash","tool_input":{"command":"true"}}`, model.Approval, "four"},
		{"qwen-code", `{"hook_event_name":"Stop","session_id":"five"}`, model.Done, "five"},
		{"gemini", `{"hook_event_name":"AfterAgent","session_id":"six"}`, model.Done, "six"},
	} {
		e, err := Decode(tc.agent, []byte(tc.input))
		if err != nil || e.Reason != tc.reason || e.AgentID != tc.id {
			t.Errorf("%+v %v", e, err)
		}
	}
}

func TestClaudePostToolClearsOnlyAskUserQuestion(t *testing.T) {
	for _, name := range []string{"AskUserQuestion", "Bash"} {
		got, err := Decode("claude", []byte(`{"hook_event_name":"PostToolUse","tool_name":"`+name+`","tool_use_id":"fixture"}`))
		if err != nil || got.ClearAnswer != (name == "AskUserQuestion") || got.ClearApproval || got.ToolUseID != "fixture" {
			t.Fatalf("%s: %+v, %v", name, got, err)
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
