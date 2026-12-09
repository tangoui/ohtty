package agenthook

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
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
		{"gemini", `{"hook_event_name":"Notification","session_id":"six","notification_type":"ToolPermission","message":"Tool requires confirmation","details":{"type":"exec","title":"Run ls"}}`, model.Approval, "six"},
		{"gemini", `{"hook_event_name":"Notification","session_id":"six","notification_type":"ToolPermission","details":{"type":"ask_user"}}`, model.Answer, "six"},
		{"qwen-code", `{"hook_event_name":"Notification","session_id":"five","notification_type":"permission_prompt","message":"Qwen Code needs your permission"}`, model.Approval, "five"},
		{"qwen-code", `{"hook_event_name":"Notification","session_id":"five","notification_type":"idle_prompt"}`, "", "five"},
		{"qwen-code", `{"hook_event_name":"StopFailure","session_id":"five","error":"loop_detected"}`, model.Failure, "five"},
		{"kimi", `{"hook_event_name":"PreToolUse","session_id":"eight","tool_name":"AskUserQuestion","tool_call_id":"c1"}`, model.Answer, "eight"},
		{"kimi", `{"hook_event_name":"PreToolUse","session_id":"eight","tool_name":"Shell","tool_call_id":"c2"}`, "", "eight"},
		{"kimi", `{"hook_event_name":"StopFailure","session_id":"eight","error_type":"api","error_message":"rate limited"}`, model.Failure, "eight"},
		{"copilot", `{"hook_event_name":"ErrorOccurred","session_id":"seven","error_context":{"message":"model call failed"}}`, model.Failure, "seven"},
		{"cursor", `{"hook_event_name":"stop","session_id":"nine","status":"completed"}`, model.Done, "nine"},
		{"cursor", `{"hook_event_name":"stop","session_id":"nine","status":"error"}`, model.Failure, "nine"},
		{"cursor", `{"hook_event_name":"stop","session_id":"nine","status":"aborted"}`, "", "nine"},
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
	for _, id := range []string{"claude", "codex", "qwen-code", "opencode", "opencode2", "kimi", "copilot", "goose", "gemini", "cursor"} {
		report, err := Decode(id, []byte(TestPayload(id)))
		if err != nil || report.Reason != model.Done || report.AgentID != "" {
			t.Fatalf("%s: report = %+v, %v", id, report, err)
		}
	}
	if TestPayload("openclaw") != "" {
		t.Fatal("screen-only agent has a test hook payload")
	}
}

func TestToolCompletionClearsPendingAlerts(t *testing.T) {
	for _, tc := range []struct{ agent, input string }{
		{"gemini", `{"hook_event_name":"AfterTool","session_id":"six","tool_name":"run_shell_command"}`},
		{"kimi", `{"hook_event_name":"PostToolUse","session_id":"eight","tool_name":"AskUserQuestion","tool_call_id":"c1"}`},
		{"qwen-code", `{"hook_event_name":"PermissionDenied","session_id":"five","tool_use_id":"t"}`},
		{"copilot", `{"hook_event_name":"PostToolUse","session_id":"seven","tool_name":"bash","tool_use_id":"t"}`},
	} {
		report, err := Decode(tc.agent, []byte(tc.input))
		if err != nil || !report.ClearApproval || report.Reason != "" {
			t.Errorf("%s: %+v %v", tc.agent, report, err)
		}
	}
	report, err := Decode("gemini", []byte(`{"hook_event_name":"AfterAgent","prompt_response":"All done"}`))
	if err != nil || report.Summary != "All done" {
		t.Fatalf("Gemini summary: %+v %v", report, err)
	}
	report, err = Decode("kimi", []byte(`{"hook_event_name":"PostToolUse","tool_name":"Shell"}`))
	if err != nil || report.ClearApproval {
		t.Fatalf("Kimi cleared on an ordinary tool: %+v %v", report, err)
	}
}

func TestCursorRunningClaudeHooksIsReportedAsCursor(t *testing.T) {
	report, err := Decode("claude", []byte(`{"hook_event_name":"stop","session_id":"c","status":"completed","cursor_version":"2026.12.02"}`))
	if err != nil || report.Agent != "cursor" || report.Reason != model.Done {
		t.Fatalf("%+v %v", report, err)
	}
}

func TestGenericAgentPayloads(t *testing.T) {
	for _, tc := range []struct {
		agent, input string
		reason       model.Reason
		clear        bool
		summary      string
	}{
		{"openclaude", `{"hook_event_name":"Elicitation","session_id":"s","message":"Pick one"}`, model.Answer, false, "Pick one"},
		{"codebuddy", `{"hook_event_name":"PermissionRequest","session_id":"s","tool_name":"Bash","tool_input":{"command":"ls"}}`, model.Approval, false, "ls"},
		{"droid", `{"hook_event_name":"Notification","session_id":"s","notification_type":"permission_prompt","message":"Allow Edit?"}`, model.Approval, false, "Allow Edit?"},
		{"hermes", `{"hook_event_name":"on_human_input_request","extra":{"kind":"clarify"},"message":"Which file?"}`, model.Answer, false, "Which file?"},
		{"hermes", `{"hook_event_name":"api_request_error","error":{"message":"rate limited"}}`, model.Failure, false, "rate limited"},
		{"autohand", `{"hook_event_name":"stop","status":"error","error":"boom"}`, model.Failure, false, "boom"},
		{"cline", `{"hook_event_name":"TaskComplete","taskId":"t"}`, model.Done, false, ""},
		{"omp", `{"hook_event_name":"PostToolUse","session_id":"s"}`, "", true, ""},
		{"pi", `{"hook_event_name":"Stop","aborted":true}`, "", false, ""},
		{"kilo", `{"hook_event_name":"Stop","session_id":"s","parent_session_id":"p"}`, "", false, ""},
	} {
		report, err := Decode(tc.agent, []byte(tc.input))
		if err != nil || report.Reason != tc.reason || report.ClearApproval != tc.clear || report.Summary != tc.summary {
			t.Errorf("%s %s = %+v, %v", tc.agent, tc.input, report, err)
		}
	}
}

func TestClaudeHooksRunByOtherAgentsAreReattributed(t *testing.T) {
	for input, want := range map[string]model.CommandKind{
		`{"hookEventName":"Stop","workspaceRoot":"/w"}`:                     "grok",
		`{"hook_event_name":"Stop","prompt_id":"p"}`:                        "devin",
		`{"hook_event_name":"Stop","prompt_id":"p","transcript_path":"/t"}`: model.Claude,
	} {
		report, err := Decode("claude", []byte(input))
		if err != nil || report.Agent != want || report.Reason != model.Done {
			t.Errorf("%s = %+v, %v; want %s", input, report, err, want)
		}
	}
}

func TestEventNameOverride(t *testing.T) {
	report, err := Decode("cline", withEventName([]byte(`{"taskId":"t"}`), "TaskError"))
	if err != nil || report.Reason != model.Failure {
		t.Fatalf("report = %+v, %v", report, err)
	}
	report, err = Decode("jcode", withEventName([]byte(`{"session_id":"s"}`), "turn_end"))
	if err != nil || report.Reason != model.Done {
		t.Fatalf("report = %+v, %v", report, err)
	}
}

// TestOrcaParityPayloads covers events Orca's per-agent parsers handle that
// ohtty used to drop or misread.
func TestOrcaParityPayloads(t *testing.T) {
	for _, tc := range []struct {
		name, agent, input string
		reason             model.Reason
		prompt             bool
		clear              bool
		summary            string
	}{
		{"cursor prompt", "cursor", `{"hook_event_name":"beforeSubmitPrompt","session_id":"c","prompt":"hi"}`, "", true, false, ""},
		{"cursor via claude settings prompt", "claude", `{"hook_event_name":"UserPromptSubmit","session_id":"c","cursor_version":"1.0.0"}`, "", true, false, ""},
		{"copilot recoverable error", "copilot", `{"hook_event_name":"ErrorOccurred","session_id":"s","recoverable":true,"error_context":{"message":"retrying"}}`, "", false, false, ""},
		{"copilot fatal error", "copilot", `{"hook_event_name":"ErrorOccurred","session_id":"s","recoverable":false,"error_context":{"message":"model call failed"}}`, model.Failure, false, false, "model call failed"},
		{"qwen elicitation", "qwen-code", `{"hook_event_name":"Notification","session_id":"q","notification_type":"elicitation_dialog","message":"Pick a file"}`, model.Answer, false, false, "Pick a file"},
		{"kiro camel prompt", "kiro", `{"hook_event_name":"userPromptSubmit","session_id":"k"}`, "", true, false, ""},
		{"kiro camel tool end", "kiro", `{"hook_event_name":"postToolUse","session_id":"k"}`, "", false, true, ""},
		{"kiro reply text", "kiro", `{"hook_event_name":"stop","session_id":"k","assistant_response":"All done"}`, model.Done, false, false, "All done"},
		{"grok failure details", "grok", `{"hook_event_name":"StopFailure","hookEventName":"stop_failure","sessionId":"g","error":"rate_limit","errorDetails":"429 Too Many Requests"}`, model.Failure, false, false, "429 Too Many Requests"},
	} {
		report, err := Decode(tc.agent, []byte(tc.input))
		if err != nil || report.Reason != tc.reason || report.Prompt != tc.prompt || report.ClearApproval != tc.clear || report.Summary != tc.summary {
			t.Errorf("%s: %+v, %v", tc.name, report, err)
		}
	}
}
