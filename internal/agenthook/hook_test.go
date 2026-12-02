package agenthook

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/model"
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
		{"qwen-code", `{"hook_event_name":"PermissionRequest","session_id":"five","tool_name":"run_shell_command"}`, model.Approval, "five"},
		{"copilot", `{"hook_event_name":"Notification","sessionId":"seven","notification_type":"permission_prompt","message":"Allow?"}`, model.Approval, "seven"},
		{"copilot", `{"hook_event_name":"Notification","sessionId":"seven","notification_type":"elicitation_dialog","message":"Choose"}`, model.Answer, "seven"},
		{"copilot", `{"hook_event_name":"Stop","session_id":"seven"}`, model.Done, "seven"},
		{"goose", `{"event":"Stop","session_id":"20261202_1","last_assistant_message":"Done"}`, model.Done, "20261202_1"},
		{"kimi", `{"hook_event_name":"Stop","session_id":"eight"}`, model.Done, "eight"},
		{"opencode", `{"hook_event_name":"PermissionRequest","session_id":"ses_fixture","tool_name":"edit"}`, model.Approval, "ses_fixture"},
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

func TestCodexCompletionWithStructuredTitle(t *testing.T) {
	for _, tc := range []struct{ message, want string }{
		{`{"title":"Reply with OK"}`, "Reply with OK"},
		{`{"result":"OK"}`, ""},
		{"Done", "Done"},
	} {
		encoded := strconv.Quote(tc.message)
		input := `{"type":"agent-turn-complete","thread-id":"one","last-assistant-message":` + encoded + `}`
		got, err := Decode("codex", []byte(input))
		if err != nil || got.Reason != model.Done || got.Summary != tc.want {
			t.Fatalf("Decode(%q) summary %q, want %q, error %v", tc.message, got.Summary, tc.want, err)
		}
	}
}

func TestMissingOrUnavailableDaemonIsSilent(t *testing.T) {
	start := time.Now()
	Run([]string{"claude"}, strings.NewReader("bad"), func(string) (string, bool) { return "", false }, model.TerminalHost{})
	if time.Since(start) > 200*time.Millisecond {
		t.Fatal("missing environment blocked")
	}
	env := map[string]string{"OHTTY_IPC_ENDPOINT": t.TempDir(), "OHTTY_PANE_INSTANCE": "i", "OHTTY_PANE_ID": "p", "OHTTY_SESSION_ID": "s"}
	start = time.Now()
	Run([]string{"claude"}, strings.NewReader(`{"hook_event_name":"Stop","session_id":"id"}`), func(k string) (string, bool) {
		value, ok := env[k]
		return value, ok
	}, model.TerminalHost{})
	if time.Since(start) > 200*time.Millisecond {
		t.Fatal("socket failure exceeded 200 ms")
	}
}

func TestTestNotificationPayloads(t *testing.T) {
	for _, id := range []string{"claude", "codex", "qwen-code", "opencode", "opencode2", "kimi", "copilot", "goose"} {
		report, err := Decode(id, []byte(TestPayload(id)))
		if err != nil || report.Reason != model.Done || report.AgentID != "" {
			t.Fatalf("%s: report = %+v, %v", id, report, err)
		}
	}
	if TestPayload("aider") != "" {
		t.Fatal("screen-only agent has a test hook payload")
	}
}
