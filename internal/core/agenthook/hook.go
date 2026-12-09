package agenthook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	agentcatalog "github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/appenv"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

const limit = 256 << 10

type payload struct {
	Event            string `json:"hook_event_name"`
	GooseEvent       string `json:"event"`
	Type             string `json:"type"`
	NotificationType string `json:"notification_type"`
	Message          string `json:"message"`
	Assistant        string `json:"last_assistant_message"`
	CodexAssistant   string `json:"last-assistant-message"`
	SessionID        string `json:"session_id"`
	CopilotSessionID string `json:"sessionId"`
	ThreadID         string `json:"thread-id"`
	TurnID           string `json:"turn-id"`
	Tool             string `json:"tool_name"`
	ToolUseID        string `json:"tool_use_id"`
	ToolCallID       string `json:"tool_call_id"`
	StructuredTurnID string `json:"turn_id"`
	Source           string `json:"source"`
	AgentType        string `json:"agent_type"`
	PromptResponse   string `json:"prompt_response"`
	Status           string `json:"status"`
	CursorVersion    string `json:"cursor_version"`
	ErrorContext     any    `json:"error_context"`
	ErrorMessage     string `json:"error_message"`
	Error            any    `json:"error"`
	Recoverable      bool   `json:"recoverable"`
	ToolInput        struct {
		Command string `json:"command"`
	} `json:"tool_input"`
	Details struct {
		Type  string `json:"type"`
		Title string `json:"title"`
	} `json:"details"`
}

// errorText reads the error fields agents attach to failure events. Qwen
// sends a string or an object, Kimi a separate error_message.
func (p payload) errorText() string {
	if p.ErrorMessage != "" {
		return p.ErrorMessage
	}
	for _, field := range []any{p.Error, p.ErrorContext} {
		switch value := field.(type) {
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

// dedicatedDecoders lists agents with their own decoding below; every other
// hook-capable agent uses decodeGeneric.
var dedicatedDecoders = map[string]bool{
	"claude": true, "codex": true, "copilot": true, "goose": true, "qwen-code": true,
	"opencode": true, "opencode2": true, "gemini": true, "kimi": true, "cursor": true,
}

func Decode(agent string, b []byte) (ipc.HookReport, error) {
	if len(b) > limit {
		return ipc.HookReport{}, errors.New("invalid hook input")
	}
	var f fields
	if json.Unmarshal(b, &f) != nil {
		return ipc.HookReport{}, errors.New("invalid hook input")
	}
	// Grok runs the hooks in ~/.claude/settings.json too; only its payloads
	// carry the camelCase hookEventName and workspaceRoot.
	if agent == "claude" && (f["hookEventName"] != nil || f["workspaceRoot"] != nil) {
		agent = "grok"
	}
	// Devin reads ~/.claude/settings.json by default; unlike Claude Code it
	// sends prompt_id and no transcript_path.
	if agent == "claude" && f["prompt_id"] != nil && f["transcript_path"] == nil {
		agent = "devin"
	}
	if !dedicatedDecoders[agent] {
		item, known := agentcatalog.Lookup(agentcatalog.ID(agent))
		if !known || !item.HasHooks {
			return ipc.HookReport{}, errors.New("unknown agent")
		}
		return decodeGeneric(agent, f)
	}
	var p payload
	if json.Unmarshal(b, &p) != nil {
		return ipc.HookReport{}, errors.New("invalid hook input")
	}
	report := ipc.HookReport{Agent: model.CommandKind(agent), AgentID: model.SafeSummary(p.SessionID), TurnID: model.SafeSummary(p.TurnID)}
	report.Event = p.Event
	report.Startup = p.Source
	if report.TurnID == "" {
		report.TurnID = model.SafeSummary(p.StructuredTurnID)
	}
	// Cursor Agent also runs the hooks in ~/.claude/settings.json; its payload
	// carries cursor_version, so report those as Cursor rather than Claude.
	if agent == "claude" && p.CursorVersion != "" {
		agent = "cursor"
		report.Agent = "cursor"
	}
	switch agent {
	case "cursor":
		switch p.Event {
		case "stop", "Stop":
			// An aborted turn was stopped by the user, who is already there.
			switch p.Status {
			case "error":
				report.Reason = model.Failure
			case "aborted":
			default:
				report.Reason = model.Done
			}
		case "sessionStart", "SessionStart":
			report.Identity = true
		case "beforeSubmitPrompt", "UserPromptSubmit":
			report.Prompt = true
		}
	case "claude":
		if p.AgentType != "" && strings.HasPrefix(p.AgentType, "teammate") {
			return ipc.HookReport{}, nil
		}
		report.ToolUseID = model.SafeSummary(p.ToolUseID)
		switch p.Event {
		case "PreToolUse":
			if p.Tool == "AskUserQuestion" {
				report.Reason, report.Summary = model.Answer, p.Tool
			}
		case "PostToolUse", "PostToolUseFailure":
			report.ClearAnswer = p.Tool == "AskUserQuestion"
		case "PermissionRequest":
			report.Reason, report.Summary = model.Approval, p.Tool
			if p.ToolInput.Command != "" {
				report.Summary = p.ToolInput.Command
			}
		case "Notification":
			switch p.NotificationType {
			case "permission_prompt":
				report.Reason = model.Approval
			case "idle_prompt", "elicitation_dialog", "elicitation":
				report.Reason = model.Answer
			}
			report.Summary = p.Message
		case "Stop":
			report.Reason, report.Summary = model.Done, p.Assistant
		case "SessionStart":
			report.Identity = true
		case "UserPromptSubmit":
			report.Prompt = true
		}
	case "codex":
		report.ToolUseID = model.SafeSummary(p.ToolUseID)
		if p.Type == "agent-turn-complete" {
			report.Event = "notify"
			report.Reason, report.AgentID, report.Summary = model.Done, model.SafeSummary(p.ThreadID), model.CodexCompletionSummary(p.CodexAssistant)
		}
		switch p.Event {
		case "PermissionRequest":
			report.Reason, report.Summary = model.Approval, p.Tool
			if p.ToolInput.Command != "" {
				report.Summary = p.ToolInput.Command
			}
		case "PostToolUse":
			report.ClearApproval = true
		case "Stop":
			report.Reason, report.Summary = model.Done, model.CodexCompletionSummary(p.Assistant)
		case "SessionStart":
			report.Identity = true
		case "UserPromptSubmit":
			report.Prompt = true
		}
	case "copilot":
		if report.AgentID == "" {
			report.AgentID = model.SafeSummary(p.CopilotSessionID)
		}
		report.ToolUseID = model.SafeSummary(p.ToolUseID)
		switch p.Event {
		case "Stop":
			report.Reason, report.Summary = model.Done, p.Assistant
		case "Notification":
			switch p.NotificationType {
			case "permission_prompt":
				report.Reason = model.Approval
			case "elicitation_dialog":
				report.Reason = model.Answer
			}
			report.Summary = p.Message
		case "PostToolUse", "PostToolUseFailure":
			report.ClearApproval = true
		case "ErrorOccurred":
			// Copilot retries a recoverable error itself; the turn goes on.
			if !p.Recoverable {
				report.Reason, report.Summary = model.Failure, p.errorText()
			}
		case "SessionStart":
			report.Identity = true
		case "UserPromptSubmit":
			report.Prompt = true
		}
	case "goose":
		report.Event = p.GooseEvent
		if p.GooseEvent == "Stop" && p.Assistant != "" {
			report.Reason, report.Summary = model.Done, p.Assistant
		}
	case "qwen-code", "opencode", "opencode2":
		report.ToolUseID = model.SafeSummary(p.ToolUseID)
		if report.ToolUseID == "" {
			report.ToolUseID = model.SafeSummary(p.ToolCallID)
		}
		switch p.Event {
		case "Stop", "AfterAgent":
			report.Reason, report.Summary = model.Done, p.Assistant
		case "StopFailure":
			report.Reason, report.Summary = model.Failure, p.errorText()
		case "PermissionRequest":
			report.Reason, report.Summary = model.Approval, p.Tool
			if p.ToolInput.Command != "" {
				report.Summary = p.ToolInput.Command
			}
		case "Notification":
			// idle_prompt follows Stop, which already reported completion.
			switch p.NotificationType {
			case "permission_prompt":
				report.Reason, report.Summary = model.Approval, p.Message
			case "elicitation_dialog":
				report.Reason, report.Summary = model.Answer, p.Message
			}
		case "PostToolUse", "PostToolUseFailure", "PermissionDenied":
			report.ClearApproval = true
		case "SessionStart":
			report.Identity = true
		case "UserPromptSubmit":
			report.Prompt = true
		}
	case "gemini":
		switch p.Event {
		case "AfterAgent":
			report.Reason, report.Summary = model.Done, p.PromptResponse
		case "Notification":
			if p.NotificationType == "ToolPermission" {
				report.Reason, report.Summary = model.Approval, p.Message
				if p.Details.Type == "ask_user" {
					report.Reason = model.Answer
				}
				if p.Details.Title != "" {
					report.Summary = p.Details.Title
				}
			}
		case "AfterTool":
			// Gemini sends no tool call id; the pane's pending alert is cleared.
			report.ClearApproval = true
		case "SessionStart":
			report.Identity = true
		case "BeforeAgent":
			report.Prompt = true
		}
	case "kimi":
		report.ToolUseID = model.SafeSummary(p.ToolCallID)
		switch p.Event {
		case "Stop":
			report.Reason = model.Done
		case "StopFailure":
			report.Reason, report.Summary = model.Failure, p.errorText()
		case "PreToolUse":
			if p.Tool == "AskUserQuestion" {
				report.Reason, report.Summary = model.Answer, p.Tool
			}
		case "PostToolUse", "PostToolUseFailure":
			report.ClearApproval = p.Tool == "AskUserQuestion"
		case "SessionStart":
			report.Identity = true
		case "UserPromptSubmit":
			report.Prompt = true
		}
	default:
		item, known := agentcatalog.Lookup(agentcatalog.ID(agent))
		if !known || !item.HasHooks {
			return ipc.HookReport{}, errors.New("unknown agent")
		}
		switch p.Event {
		case "Stop", "AfterAgent", "stop", "agent.end", "turn_end", "agent_end", "post_llm_call":
			report.Reason, report.Summary = model.Done, p.Assistant
		case "PermissionRequest", "pre_approval_request":
			report.Reason, report.Summary = model.Approval, p.Tool
		}
	}
	report.Summary = model.SafeSummary(report.Summary)
	return report, nil
}

func Run(args []string, in io.Reader, env func(string) (string, bool), host model.TerminalHost) {
	if len(args) == 0 {
		return
	}
	// OHTTY_HOOK_DEBUG=1 reports why a hook was dropped; agents ignore the
	// hook's output, so it stays quiet otherwise.
	debug := func(format string, a ...any) {
		if appenv.Value(env, "HOOK_DEBUG") == "1" {
			fmt.Fprintf(os.Stderr, "ohtty notify: "+format+"\n", a...)
		}
	}
	// Antigravity requires a JSON reply on stdout; an empty decision lets the
	// agent go on, and "stop" lets a finished turn end.
	reply := "{}"
	if args[0] == "antigravity" {
		defer func() { fmt.Fprintln(os.Stdout, reply) }()
	}
	endpoint := appenv.Value(env, "IPC_ENDPOINT")
	pane := appenv.Value(env, "PANE_ID")
	session := appenv.Value(env, "SESSION_ID")
	instance := appenv.Value(env, "PANE_INSTANCE")
	external := endpoint == "" && pane == "" && session == "" && instance == "" &&
		appenv.Value(env, "HOOK_SOURCE") == ""
	if !external && (endpoint == "" || pane == "" || session == "" || instance == "") {
		debug("incomplete terminal environment")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	defer cancel()
	var b []byte
	if jcode, ok := env("JCODE_HOOK_PAYLOAD"); ok && args[0] == "jcode" {
		// jcode passes observer hook data in the environment, not on stdin.
		b = []byte(jcode)
	} else if args[0] == "aider" {
		// Aider's notifications command carries no data; it runs whenever
		// Aider waits for the user after a reply.
		b = []byte(`{"hook_event_name":"Stop"}`)
	} else if len(args) > 1 {
		b = []byte(args[len(args)-1])
	} else {
		result := make(chan []byte, 1)
		go func() {
			data, err := io.ReadAll(io.LimitReader(in, limit+1))
			if err != nil {
				data = nil
			}
			result <- data
		}()
		select {
		case b = <-result:
		case <-ctx.Done():
			debug("reading the payload timed out")
			return
		}
	}
	event := appenv.Value(env, "HOOK_EVENT")
	if jcodeEvent, ok := env("JCODE_HOOK_EVENT"); ok && event == "" && args[0] == "jcode" {
		event = jcodeEvent
	}
	b = withEventName(b, event)
	report, err := Decode(args[0], b)
	if report.Reason == model.Done && args[0] == "antigravity" {
		reply = `{"decision":"stop"}`
	}
	if err != nil || (report.Reason == "" && !report.ClearApproval && !report.ClearAnswer && !report.Identity && !report.Prompt) {
		debug("payload carries no event (%v)", err)
		return
	}
	if report.Agent == "qwen-code" && report.Reason == model.Done && appenv.Value(env, "QWEN_MANAGED_RESULT") == "1" {
		return // The managed Qwen JSON stream already reports completion.
	}
	report.Instance = instance
	report.Origin = appenv.Value(env, "HOOK_SOURCE")
	if p := report.Event; p == "notify" {
		report.Origin = "notify"
	}
	// Reports without ohtty's environment still reach the daemon: it finds
	// the pane from the hook's processes, or alerts for Claude and Codex in
	// other terminals.
	profile, err := ipc.OpenHookProfile(endpoint)
	if err != nil {
		debug("open profile: %v", err)
		return
	}
	remote, err := client.Dial(ctx, profile)
	request := ipc.Control{Op: "notifyEvent", SessionID: session, PaneID: pane, Hook: report}
	if external {
		if err == nil {
			defer remote.Close()
			request.Op = "notifyExternalEvent"
			request.Hook.TerminalHost = host
			_ = remote.Call(ctx, request, nil)
		}
		return
	}
	if err != nil {
		debug("dial: %v (queued)", err)
		queuePending(profile, request)
		return
	}
	defer remote.Close()
	err = remote.Call(ctx, request, nil)
	if errors.Is(err, io.ErrClosedPipe) {
		queuePending(profile, request)
	}
	if err != nil {
		debug("%s %s: %v", report.Agent, request.Op, err)
	}
}

// withEventName names the event of payloads that do not carry one: Cline
// runs a script per event (OHTTY_HOOK_EVENT), jcode sets JCODE_HOOK_EVENT.
func withEventName(b []byte, event string) []byte {
	if event == "" {
		return b
	}
	var f map[string]any
	if json.Unmarshal(b, &f) != nil || f == nil {
		f = map[string]any{}
	}
	f["hook_event_name"] = event
	if out, err := json.Marshal(f); err == nil {
		return out
	}
	return b
}
