package claude

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/tangoui/ohtty/internal/core/agent"
)

type Adapter struct{}

func (Adapter) Capabilities() agent.Capabilities {
	return agent.Capabilities{Questions: true, Approval: true, Models: true, Effort: true}
}

type run struct {
	process              *agent.JSONProcess
	events               chan agent.ChatEvent
	mutex                sync.Mutex
	pending              map[string]json.RawMessage
	composerReplies      map[string]chan composerReply
	composerReady        chan struct{}
	composerDefaultModel string
	composer             agent.ComposerState
	appliedComposer      agent.ComposerSelection
	permissionUncertain  bool
	bypassReady          bool
}

func (Adapter) Open(ctx context.Context, request agent.StartRequest) (agent.Run, error) {
	if !request.Trusted {
		return nil, errors.New("choose a trusted directory before starting Claude in chat")
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--replay-user-messages", "--permission-prompt-tool", "stdio"}
	if request.ResumeExact != "" {
		args = append(args, "--resume", request.ResumeExact)
	}
	if request.ClaudeAllowBypass {
		args = append(args, "--allow-dangerously-skip-permissions")
	}
	process, err := agent.StartJSONProcess(ctx, request, args)
	if err != nil {
		return nil, err
	}
	r := &run{process: process, events: make(chan agent.ChatEvent, 128), pending: make(map[string]json.RawMessage),
		composerReplies: make(map[string]chan composerReply), composerReady: make(chan struct{}), bypassReady: request.ClaudeAllowBypass}
	if request.ResumeExact != "" {
		configRoot := os.Getenv("CLAUDE_CONFIG_DIR")
		for _, entry := range request.Env {
			if value, ok := strings.CutPrefix(entry, "CLAUDE_CONFIG_DIR="); ok {
				configRoot = value
			}
		}
		if configRoot == "" {
			if home, err := os.UserHomeDir(); err == nil {
				configRoot = filepath.Join(home, ".claude")
			}
		}
		if events, err := savedHistory(configRoot, request.Directory, request.ResumeExact); err == nil {
			for _, event := range events {
				r.events <- event
			}
		}
	}
	go func() {
		defer close(r.events)
		process.Read(func(raw json.RawMessage) {
			if r.receiveComposer(raw) {
				return
			}
			event := decode(raw)
			if event.Kind == "" {
				return
			}
			if event.Request != "" {
				var frame struct {
					Request struct{ Input json.RawMessage }
				}
				_ = json.Unmarshal(raw, &frame)
				r.mutex.Lock()
				r.pending[event.Request] = frame.Request.Input
				r.mutex.Unlock()
			}
			event.ID = rand.Text()
			select {
			case r.events <- event:
			case <-ctx.Done():
			}
		})
	}()
	go r.discoverComposer(ctx)
	return r, nil
}

func (r *run) PID() int                          { return r.process.PID() }
func (r *run) Events() <-chan agent.ChatEvent    { return r.events }
func (r *run) Release(ctx context.Context) error { return r.process.Release(ctx) }
func (r *run) Fork(context.Context) (string, error) {
	return "", errors.New("Claude fork requires the CLI or a new context draft")
}

func (r *run) control(operation string, fields map[string]any) error {
	if fields == nil {
		fields = make(map[string]any)
	}
	fields["subtype"] = operation
	return r.process.Write(map[string]any{"type": "control_request", "request_id": rand.Text(), "request": fields})
}

func (r *run) Send(ctx context.Context, p agent.Prompt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(p.Images) > 0 {
		return errors.New("this Claude chat does not support images")
	}
	if p.Composer == nil && p.Model != "" {
		if err := r.callComposer(ctx, "set_model", map[string]any{"model": p.Model}, nil); err != nil {
			return err
		}
	}
	if p.Composer == nil && p.Effort != "" {
		if err := r.callComposer(ctx, "apply_flag_settings", map[string]any{"settings": map[string]any{"effortLevel": p.Effort}}, nil); err != nil {
			return err
		}
	}
	return r.process.Write(map[string]any{"type": "user", "uuid": p.ClientID, "message": map[string]any{"role": "user", "content": p.Text}})
}

func (r *run) Interrupt(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.control("interrupt", nil)
}

func (r *run) Resolve(ctx context.Context, decision agent.Decision) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	input, known := r.pending[decision.Request]
	if !known {
		return errors.New("approval is no longer pending")
	}
	result := map[string]any{"behavior": "deny", "message": "User declined"}
	if decision.Choice == "allow" {
		var updated map[string]any
		if json.Unmarshal(input, &updated) != nil || updated == nil {
			updated = make(map[string]any)
		}
		if len(decision.Answers) > 0 {
			answers := make(map[string]string)
			for question, items := range decision.Answers {
				for _, item := range items {
					if answers[question] != "" {
						answers[question] += ", "
					}
					answers[question] += item
				}
			}
			updated["answers"] = answers
		}
		result = map[string]any{"behavior": "allow", "updatedInput": updated}
	}
	err := r.process.Write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": decision.Request, "response": result}})
	if err == nil {
		delete(r.pending, decision.Request)
	}
	return err
}

func decode(raw json.RawMessage) agent.ChatEvent {
	var frame struct {
		Type, Subtype string
		Session       string `json:"session_id"`
		RequestID     string `json:"request_id"`
		UUID          string `json:"uuid"`
		IsReplay      bool   `json:"isReplay"`
		Result        string
		IsError       bool `json:"is_error"`
		Message       json.RawMessage
		Text          string
		Event         struct {
			Type  string
			Index int
			Delta struct{ Type, Text string }
		}
		Request struct {
			Subtype string
			Tool    string `json:"tool_name"`
			Input   struct {
				Command   string
				Questions []struct {
					Question    string
					MultiSelect bool
					Options     []struct{ Label string }
				}
			}
		}
	}
	if json.Unmarshal(raw, &frame) != nil {
		return agent.ChatEvent{}
	}
	switch frame.Type {
	case "system":
		if frame.Subtype == "init" && frame.Session != "" {
			return agent.ChatEvent{Kind: "session", Text: frame.Session}
		}
		if frame.Subtype == "warning" {
			if frame.Text == "" {
				_ = json.Unmarshal(frame.Message, &frame.Text)
			}
			if frame.Text != "" {
				return agent.ChatEvent{Kind: "notice", Text: frame.Text}
			}
		}
	case "stream_event":
		if frame.Event.Delta.Type == "text_delta" {
			return agent.ChatEvent{Kind: "delta", Role: "assistant", Text: frame.Event.Delta.Text, Item: fmt.Sprint(frame.Event.Index)}
		}
	case "assistant":
		var message struct {
			Content []struct {
				Type, Name, ID string
				Input          json.RawMessage
			}
		}
		_ = json.Unmarshal(frame.Message, &message)
		for _, entry := range message.Content {
			if entry.Type == "tool_use" {
				return agent.ChatEvent{Kind: "tool", Item: entry.ID, Text: agent.ToolCallLabel(entry.Name, entry.Input)}
			}
		}
	case "user":
		if frame.IsReplay {
			return agent.ChatEvent{Kind: "accepted", Text: frame.UUID}
		}
		var message struct {
			Content []struct {
				Type      string
				ToolUseID string `json:"tool_use_id"`
				Content   json.RawMessage
			}
		}
		_ = json.Unmarshal(frame.Message, &message)
		for _, block := range message.Content {
			if block.Type == "tool_result" {
				detail, code := agent.ToolOutput(block.Content)
				return agent.ChatEvent{Kind: "tool-result", Item: block.ToolUseID, Detail: detail, ExitCode: code}
			}
		}
	case "control_request":
		if frame.Request.Subtype != "can_use_tool" {
			break
		}
		if frame.Request.Tool == "AskUserQuestion" {
			event := agent.ChatEvent{Kind: "question", Request: frame.RequestID, Text: "Claude is asking for input"}
			for _, q := range frame.Request.Input.Questions {
				item := agent.Question{ID: q.Question, Text: q.Question, Multiple: q.MultiSelect}
				for _, option := range q.Options {
					item.Options = append(item.Options, option.Label)
				}
				event.Questions = append(event.Questions, item)
			}
			return event
		}
		text := frame.Request.Tool
		if frame.Request.Input.Command != "" {
			text = frame.Request.Input.Command
		}
		return agent.ChatEvent{Kind: "approval", Request: frame.RequestID, Text: text, Choices: []string{"allow", "deny"}}
	case "result":
		kind := "done"
		if frame.IsError {
			kind = "error"
		}
		return agent.ChatEvent{Kind: kind, Text: frame.Result}
	}
	return agent.ChatEvent{}
}
