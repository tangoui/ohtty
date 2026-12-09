package codex

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
)

type Adapter struct{}

func (Adapter) Capabilities() agent.Capabilities {
	return agent.Capabilities{Attachments: true, Models: true, Effort: true, Approval: true, Questions: true, Fork: true}
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int
		Message string
	} `json:"error,omitempty"`
}

type run struct {
	process   rpcTransport
	shared    bool
	expected  string
	events    chan agent.ChatEvent
	requestID atomic.Uint64
	mutex     sync.Mutex
	awaiting  map[string]chan message
	pending   map[string]string
	thread    string
	turn      string
	composer  composerConfig
}

type rpcTransport interface {
	PID() int
	Write(any) error
	Read(func(json.RawMessage))
	Done() <-chan struct{}
	Release(context.Context) error
}

func (Adapter) Open(ctx context.Context, request agent.StartRequest) (agent.Run, error) {
	process, err := agent.StartJSONProcess(ctx, request, []string{"app-server", "--listen", "stdio://"})
	if err != nil {
		return nil, err
	}
	result, err := openRun(ctx, request, process, false)
	if request.ResumeExact == "" || err == nil || !strings.Contains(err.Error(), "active writer") {
		return result, err
	}
	shared, connectErr := connectSharedServer(ctx, request)
	if connectErr != nil {
		return nil, errors.Join(err, connectErr)
	}
	result, connectErr = openRun(ctx, request, shared, true)
	if connectErr != nil {
		return nil, errors.Join(err, connectErr)
	}
	return result, nil
}

func openRun(ctx context.Context, request agent.StartRequest, process rpcTransport, shared bool) (agent.Run, error) {
	r := &run{process: process, shared: shared, expected: request.ResumeExact, events: make(chan agent.ChatEvent, 128), awaiting: map[string]chan message{}, pending: map[string]string{}}
	go func() {
		defer close(r.events)
		process.Read(func(raw json.RawMessage) {
			var frame message
			if json.Unmarshal(raw, &frame) != nil {
				return
			}
			if frame.Method == "" && len(frame.ID) != 0 {
				r.mutex.Lock()
				reply := r.awaiting[string(frame.ID)]
				r.mutex.Unlock()
				if reply != nil {
					select {
					case reply <- frame:
					default:
					}
				}
				return
			}
			if shared {
				var scope struct{ ThreadID string }
				if json.Unmarshal(frame.Params, &scope) != nil || scope.ThreadID != r.expected {
					return
				}
			}
			event := decode(frame)
			if event.Kind == "" {
				return
			}
			r.mutex.Lock()
			if event.Request != "" {
				r.pending[event.Request] = frame.Method
			}
			if event.Kind == "working" {
				r.turn = event.Turn
			}
			if (event.Kind == "done" || event.Kind == "error") && r.turn == event.Turn {
				r.turn = ""
			}
			r.mutex.Unlock()
			event.ID = rand.Text()
			select {
			case r.events <- event:
			case <-ctx.Done():
			}
		})
	}()
	var err error
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err = r.call(setup, "initialize", map[string]any{"clientInfo": map[string]string{"name": "ohtty", "title": "ohtty", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}, nil); err == nil {
		err = r.process.Write(map[string]any{"method": "initialized"})
	}
	var state threadResult
	if err == nil {
		params := map[string]any{"cwd": request.Directory}
		method := "thread/start"
		if request.ForkExact != "" {
			method = "thread/fork"
			params["threadId"] = request.ForkExact
		} else if request.ResumeExact != "" {
			method = "thread/resume"
			params["threadId"] = request.ResumeExact
			params["excludeTurns"] = false
		}
		err = r.call(setup, method, params, &state)
	}
	if err == nil && (state.Thread.ID == "" || state.Thread.ID == request.ForkExact || request.ResumeExact != "" && state.Thread.ID != request.ResumeExact) {
		err = errors.New("Codex returned a different conversation ID")
	}
	if err == nil && shared && state.Thread.Status.Type == "active" {
		err = i18n.NewError("backend.codexOriginalBusy")
	}
	if err != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer closeCancel()
		_ = process.Release(closeCtx)
		return nil, err
	}
	r.thread = state.Thread.ID
	r.setComposerBaseline(state)
	go r.discoverComposer(ctx)
	// Emit identity and saved history before live turns can be requested.
	events := []agent.ChatEvent{{ID: "session:" + state.Thread.ID, Kind: "session", Text: state.Thread.ID}}
	for _, turn := range state.Thread.Turns {
		for _, item := range turn.Items {
			event := decodeItem(turn.ID, item)
			if event.Kind != "" {
				event.Kind = "history-" + event.Kind
				event.ID = "history:" + turn.ID + ":" + event.Item
				events = append(events, event)
			}
		}
	}
	if len(events) > 96 {
		events = append(events[:1], events[len(events)-95:]...)
	}
	for _, event := range events {
		select {
		case r.events <- event:
		case <-process.Done():
			return nil, errors.New("Codex app server closed")
		}
	}
	return r, nil
}

type threadResult struct {
	Model, ModelProvider, ServiceTier, ReasoningEffort string
	ApprovalPolicy, Sandbox                            json.RawMessage
	Thread                                             struct {
		ID     string
		Status struct{ Type string }
		Turns  []struct {
			ID    string
			Items []json.RawMessage
		}
	}
}

func (r *run) PID() int                       { return r.process.PID() }
func (r *run) UsesSharedServer() bool         { return r.shared }
func (r *run) Events() <-chan agent.ChatEvent { return r.events }

func (r *run) call(ctx context.Context, method string, params any, output any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := r.requestID.Add(1)
	key := strconv.FormatUint(id, 10)
	replies := make(chan message, 1)
	r.mutex.Lock()
	r.awaiting[key] = replies
	r.mutex.Unlock()
	defer func() { r.mutex.Lock(); delete(r.awaiting, key); r.mutex.Unlock() }()
	if err := r.process.Write(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.process.Done():
		return errors.New("Codex app server closed")
	case reply := <-replies:
		if reply.Error != nil {
			return fmt.Errorf("%s: %s", method, reply.Error.Message)
		}
		if output != nil {
			return json.Unmarshal(reply.Result, output)
		}
		return nil
	}
}

func (r *run) Send(ctx context.Context, p agent.Prompt) error {
	input := []map[string]any{{"type": "text", "text": p.Text, "textElements": []any{}}}
	for _, path := range p.Images {
		input = append(input, map[string]any{"type": "localImage", "path": path})
	}
	params := map[string]any{"threadId": r.thread, "input": input}
	if p.ClientID != "" {
		params["clientUserMessageId"] = p.ClientID
	}
	if p.Composer != nil {
		if err := r.composerTurnParams(params, *p.Composer); err != nil {
			return err
		}
	}
	if p.Composer == nil && p.Model != "" {
		params["model"] = p.Model
	}
	if p.Composer == nil && p.Effort != "" {
		params["effort"] = p.Effort
	}
	var result struct{ Turn struct{ ID string } }
	if err := r.call(ctx, "turn/start", params, &result); err != nil {
		return err
	}
	if p.Composer != nil {
		r.markComposerApplied(*p.Composer)
	}
	r.mutex.Lock()
	if r.turn == "" {
		r.turn = result.Turn.ID
	}
	r.mutex.Unlock()
	return nil
}

func (r *run) Interrupt(ctx context.Context) error {
	r.mutex.Lock()
	turn := r.turn
	r.mutex.Unlock()
	if turn == "" {
		return errors.New("no active Codex turn")
	}
	return r.call(ctx, "turn/interrupt", map[string]string{"threadId": r.thread, "turnId": turn}, nil)
}

func (r *run) Resolve(ctx context.Context, d agent.Decision) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	method, ok := r.pending[d.Request]
	if !ok {
		return errors.New("approval is no longer pending")
	}
	var result any
	switch method {
	case "item/tool/requestUserInput":
		answers := map[string]any{}
		for id, values := range d.Answers {
			answers[id] = map[string]any{"answers": values}
		}
		result = map[string]any{"answers": answers}
	case "item/permissions/requestApproval":
		// Grant the exact set only through an explicit provider permission UI.
		result = map[string]any{"permissions": map[string]any{}, "scope": "turn"}
	default:
		result = map[string]string{"decision": d.Choice}
	}
	err := r.process.Write(map[string]any{"id": json.RawMessage(d.Request), "result": result})
	if err == nil {
		delete(r.pending, d.Request)
	}
	return err
}

func (r *run) Release(ctx context.Context) error {
	if r.shared {
		// Unsubscribe only from this thread. The server can continue serving
		// other terminal tabs and this thread can be resumed by the next TUI.
		_ = r.call(ctx, "thread/unsubscribe", map[string]string{"threadId": r.thread}, nil)
	}
	return r.process.Release(ctx)
}

func (r *run) Fork(ctx context.Context) (string, error) {
	var value threadResult
	err := r.call(ctx, "thread/fork", map[string]any{"threadId": r.thread}, &value)
	if err == nil && (value.Thread.ID == "" || value.Thread.ID == r.thread) {
		err = errors.New("Codex did not create a new conversation")
	}
	if err == nil {
		err = r.call(ctx, "thread/unsubscribe", map[string]string{"threadId": value.Thread.ID}, nil)
	}
	return value.Thread.ID, err
}

func decode(frame message) agent.ChatEvent {
	var params struct {
		TurnID, ItemID, Delta, Command, Reason string
		Summary, Message, Details              string
		Turn                                   struct {
			ID, Status string
			Error      *struct{ Message string }
		}
		AvailableDecisions []string
		Item               json.RawMessage
		Questions          []struct {
			ID, Question string
			Options      []struct{ Label string }
		}
	}
	if json.Unmarshal(frame.Params, &params) != nil {
		return agent.ChatEvent{}
	}
	event := agent.ChatEvent{Turn: params.TurnID, Item: params.ItemID}
	switch frame.Method {
	case "configWarning", "deprecationNotice":
		if params.Summary != "" {
			event.Kind, event.Text, event.Detail = "notice", params.Summary, params.Details
		}
	case "warning":
		if params.Message != "" {
			event.Kind, event.Text = "notice", params.Message
		}
	case "turn/started":
		event.Kind, event.Turn = "working", params.Turn.ID
	case "turn/completed":
		event.Kind, event.Turn = "done", params.Turn.ID
		if params.Turn.Error != nil {
			event.Kind, event.Text = "error", params.Turn.Error.Message
		}
	case "item/agentMessage/delta":
		event.Kind, event.Role, event.Text = "delta", "assistant", params.Delta
	case "item/started", "item/completed":
		event = decodeItem(params.TurnID, params.Item)
		if frame.Method == "item/started" && event.Kind == "message" {
			return agent.ChatEvent{}
		}
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval":
		event.Kind, event.Request, event.Text = "approval", string(frame.ID), params.Command
		if event.Text == "" {
			event.Text = params.Reason
		}
		if event.Text == "" {
			event.Text = frame.Method
		}
		event.Choices = params.AvailableDecisions
		if frame.Method == "item/permissions/requestApproval" {
			event.Choices = []string{"decline"}
		}
		if len(event.Choices) == 0 {
			event.Choices = []string{"accept", "decline"}
		}
	case "item/tool/requestUserInput":
		event.Kind, event.Request, event.Text = "question", string(frame.ID), "Codex is asking for input"
		for _, question := range params.Questions {
			q := agent.Question{ID: question.ID, Text: question.Question}
			for _, option := range question.Options {
				q.Options = append(q.Options, option.Label)
			}
			event.Questions = append(event.Questions, q)
		}
	}
	return event
}

func decodeItem(turn string, raw json.RawMessage) agent.ChatEvent {
	var item struct {
		ID, Type, Text, Command, Status, AggregatedOutput string
		Content                                           []struct{ Type, Text string }
		Arguments, Result                                 json.RawMessage
		Tool                                              string
		ExitCode                                          *int
	}
	if json.Unmarshal(raw, &item) != nil {
		return agent.ChatEvent{}
	}
	event := agent.ChatEvent{Turn: turn, Item: item.ID}
	switch item.Type {
	case "agentMessage":
		event.Kind, event.Role, event.Text = "message", "assistant", item.Text
	case "userMessage":
		event.Kind, event.Role = "message", "user"
		for _, part := range item.Content {
			if part.Type == "text" {
				event.Text += part.Text
			}
		}
	case "commandExecution":
		event.Kind, event.Text = "tool", item.Command
		event.Detail, event.ExitCode = item.AggregatedOutput, item.ExitCode
	case "dynamicToolCall", "mcpToolCall":
		event.Kind, event.Text = "tool", agent.ToolCallLabel(item.Tool, item.Arguments)
		if event.Text == "" {
			event.Text = item.Type
		}
		event.Detail, event.ExitCode = agent.ToolOutput(item.Result)
	case "fileChange":
		event.Kind, event.Text = "tool", item.Type+" · "+item.Status
	}
	return event
}
