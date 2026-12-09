package agenthook

import (
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

// fields is a hook payload decoded without a schema. Agents disagree on key
// names and on value types, so lookups take the first non-empty string.
type fields map[string]any

func (f fields) text(keys ...string) string {
	for _, key := range keys {
		path := strings.Split(key, ".")
		var value any = map[string]any(f)
		for _, part := range path {
			object, ok := value.(map[string]any)
			if !ok {
				value = nil
				break
			}
			value = object[part]
		}
		switch value := value.(type) {
		case string:
			if value != "" {
				return value
			}
		case map[string]any:
			if message, ok := value["message"].(string); ok && message != "" {
				return message
			}
		}
	}
	return ""
}

// genericEvents maps the event names of hook-capable agents without a
// dedicated decoder onto ohtty's alerts. Most follow Claude Code's names;
// the rest are each agent's own spelling of the same moment.
var genericEvents = map[string]string{
	// The turn ended and the agent waits for input.
	"Stop": "done", "stop": "done", "TurnEnd": "done", "turn_end": "done", "agent_end": "done",
	"agent.end": "done", "on_complete": "done", "post_llm_call": "done", "TaskComplete": "done",
	"AfterAgent": "done", "agent_settled": "done", "session_stop": "done",
	// The turn failed.
	"StopFailure": "failure", "TaskError": "failure", "on_error": "failure", "api_request_error": "failure",
	"session-error": "failure", "rate-limit": "failure",
	// A tool waits for the user's approval.
	"PermissionRequest": "approval", "permission-request": "approval", "pre_approval_request": "approval",
	"on_tool_permission": "approval", "tool_approval_requested": "approval",
	// The agent asks the user a question.
	"Elicitation": "answer", "Question": "answer",
	// A pending approval or question was resolved.
	"PostToolUse": "clear", "PostToolUseFailure": "clear", "PermissionDenied": "clear", "PermissionResult": "clear",
	"post-tool": "clear", "permission-denied": "clear", "on_tool_end": "clear", "post_approval_response": "clear",
	"on_human_input_resolved": "clear", "ElicitationResult": "clear", "QuestionAnswered": "clear",
	"tool_approval_resolved": "clear", "post_tool": "clear", "postToolUse": "clear", "postToolUseFailure": "clear",
	// The session started; its id identifies the conversation in the pane.
	"SessionStart": "session", "session-start": "session", "session_start": "session", "on_session_start": "session",
	"TaskStart": "session", "agentSpawn": "session",
	// The user submitted a prompt, so earlier alerts are stale.
	"UserPromptSubmit": "prompt", "PromptSubmit": "prompt", "pre-prompt": "prompt", "TurnStart": "prompt",
	"turn_start": "prompt", "on_user_prompt": "prompt", "pre_llm_call": "prompt", "pre_agent": "prompt",
	"input": "prompt", "userPromptSubmit": "prompt",
}

// decodeGeneric reports a payload from an agent whose hooks ohtty installs
// with the shared event names above.
func decodeGeneric(agent string, f fields) (ipc.HookReport, error) {
	report := ipc.HookReport{Agent: model.CommandKind(agent)}
	report.AgentID = model.SafeSummary(f.text("session_id", "sessionId", "conversation_id", "taskId", "thread_id"))
	report.TurnID = model.SafeSummary(f.text("turn_id", "turnId", "prompt_id"))
	report.ToolUseID = model.SafeSummary(f.text("tool_use_id", "toolUseId", "tool_call_id", "toolCallId", "tool_call.id"))
	report.Startup = f.text("source")
	event := f.text("hook_event_name", "hookEventName", "event", "hookName", "hook_type")
	report.Event = event
	// Subagents report through their parent; their turns are not the user's.
	if f.text("subagentType", "parent_session_id", "agent_id") != "" {
		return ipc.HookReport{}, nil
	}
	summary := f.text("last_assistant_message", "lastAssistantMessage", "prompt_response", "response_text",
		"last_assistant_text", "turn.outputText", "assistant_response")
	tool := f.text("tool_name", "toolName", "tool_call.name")
	kind := genericEvents[event]
	switch event {
	case "Notification", "notification":
		switch f.text("notification_type", "notificationType") {
		case "permission_prompt", "approval_requested", "ToolPermission":
			kind = "approval"
		case "elicitation_dialog", "elicitation", "question_asked":
			kind = "answer"
		case "turn_completed":
			kind = "done"
		case "turn_failed":
			kind = "failure"
		}
		summary = f.text("message", "notification_message", "title")
	case "on_human_input_request":
		kind = "approval"
		if f.text("extra.kind", "kind") == "clarify" {
			kind = "answer"
		}
	}
	// A completed turn may still have failed.
	if kind == "done" {
		switch strings.ToLower(f.text("status", "agent_stop_cause", "stopReason")) {
		case "error", "failed", "empty_completion":
			kind = "failure"
		case "aborted", "interrupted", "cancelled":
			return report, nil
		}
		if aborted, _ := f["aborted"].(bool); aborted {
			return report, nil
		}
	}
	switch kind {
	case "done":
		report.Reason, report.Summary = model.Done, summary
	case "failure":
		report.Reason, report.Summary = model.Failure, f.text("error_message", "errorDetails", "error", "finalError", "error.message", "message")
	case "approval":
		report.Reason, report.Summary = model.Approval, tool
		if command := f.text("tool_input.command"); command != "" {
			report.Summary = command
		}
		if summary != "" && tool == "" {
			report.Summary = summary
		}
	case "answer":
		report.Reason, report.Summary = model.Answer, f.text("message", "title", "question")
	case "clear":
		report.ClearApproval = true
	case "session":
		report.Identity = true
	case "prompt":
		report.Prompt = true
	}
	report.Summary = model.SafeSummary(report.Summary)
	return report, nil
}
