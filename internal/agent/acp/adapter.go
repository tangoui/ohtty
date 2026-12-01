// Package acp adapts ACP session operations to the ohtty chat event model.
package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
)

// The ACP request shapes follow the AGPL MinCode OSS gateway at 5c6d22b.
var invocation = map[string]string{"opencode": "acp", "opencode2": "acp", "qwen-code": "--acp", "kimi": "acp"}

func Supports(id agent.ID) bool { return invocation[string(id)] != "" }

type Adapter struct{}

func (Adapter) Capabilities() agent.Capabilities { return agent.Capabilities{Approval: true} }

type frame struct {
	ID     json.RawMessage           `json:"id,omitempty"`
	Method string                    `json:"method,omitempty"`
	Params json.RawMessage           `json:"params,omitempty"`
	Result json.RawMessage           `json:"result,omitempty"`
	Error  *struct{ Message string } `json:"error,omitempty"`
}
type session struct {
	lifetime context.Context
	eventMu  sync.RWMutex
	closed   bool
	process  *agent.JSONProcess
	events   chan agent.ChatEvent
	mutex    sync.Mutex
	sequence atomic.Uint64
	replies  map[string]chan frame
	pending  map[string]agent.ChatEvent
	id       string
}

func (Adapter) Open(ctx context.Context, request agent.StartRequest) (agent.Run, error) {
	flag := invocation[string(request.Instance.AgentID)]
	if flag == "" || !request.Trusted {
		return nil, errors.New("ACP requires a supported CLI and a trusted workspace")
	}
	lifetime, cancel := context.WithCancel(ctx)
	process, err := agent.StartJSONProcess(lifetime, request, []string{flag})
	if err != nil {
		cancel()
		return nil, err
	}
	item := &session{lifetime: lifetime, process: process, events: make(chan agent.ChatEvent, 2048), replies: map[string]chan frame{}, pending: map[string]agent.ChatEvent{}}
	go func() {
		process.Read(func(raw json.RawMessage) { item.receive(lifetime, raw) })
		cancel()
		item.eventMu.Lock()
		item.closed = true
		close(item.events)
		item.eventMu.Unlock()
	}()
	handshake, stop := context.WithTimeout(ctx, 25*time.Second)
	defer stop()
	var init struct {
		ProtocolVersion   int
		AgentCapabilities struct{ LoadSession bool }
	}
	err = item.call(handshake, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]string{"name": "ohtty", "version": "1"}}, &init)
	if err == nil && init.ProtocolVersion != 1 {
		err = errors.New("unknown ACP protocol version")
	}
	if err == nil {
		options := map[string]any{"cwd": request.Directory, "mcpServers": []any{}}
		if request.ResumeExact != "" && init.AgentCapabilities.LoadSession {
			options["sessionId"] = request.ResumeExact
			err = item.call(handshake, "session/load", options, nil)
			item.id = request.ResumeExact
		} else if request.ResumeExact == "" {
			var result struct{ SessionID string }
			err = item.call(handshake, "session/new", options, &result)
			item.id = result.SessionID
		} else {
			err = errors.New("ACP agent cannot load the exact session")
		}
	}
	if err != nil || item.id == "" {
		cancel()
		if err == nil {
			err = errors.New("ACP agent did not return a session ID")
		}
		return nil, err
	}
	item.emit(lifetime, agent.ChatEvent{Kind: "session", Text: item.id})
	return item, nil
}

func (s *session) write(value map[string]any) error {
	value["jsonrpc"] = "2.0"
	return s.process.Write(value)
}
func (s *session) emit(ctx context.Context, event agent.ChatEvent) {
	s.eventMu.RLock()
	defer s.eventMu.RUnlock()
	if s.closed {
		return
	}
	event.ID = rand.Text()
	select {
	case s.events <- event:
	case <-ctx.Done():
	case <-s.lifetime.Done():
	}
}
func (s *session) receive(ctx context.Context, raw json.RawMessage) {
	var request frame
	if json.Unmarshal(raw, &request) != nil {
		return
	}
	key := string(request.ID)
	if request.Method == "" && key != "" {
		s.mutex.Lock()
		reply := s.replies[key]
		s.mutex.Unlock()
		if reply != nil {
			select {
			case reply <- request:
			default:
			}
		}
		return
	}
	if request.Method == "session/update" {
		if event := updateEvent(request.Params); event.Kind != "" {
			s.emit(ctx, event)
		}
		return
	}
	if request.Method == "session/request_permission" && key != "" {
		var params struct {
			ToolCall struct{ Title string }
			Options  []struct{ OptionID string }
		}
		if json.Unmarshal(request.Params, &params) == nil {
			event := agent.ChatEvent{Kind: "approval", Request: key, Text: params.ToolCall.Title}
			for _, option := range params.Options {
				event.Choices = append(event.Choices, option.OptionID)
			}
			s.mutex.Lock()
			s.pending[key] = event
			s.mutex.Unlock()
			s.emit(ctx, event)
			return
		}
	}
	if key != "" {
		_ = s.write(map[string]any{"id": request.ID, "error": map[string]any{"code": -32601, "message": "unsupported client operation"}})
	}
}
func updateEvent(raw json.RawMessage) agent.ChatEvent {
	var n struct {
		Update struct {
			SessionUpdate, MessageID, ToolCallID, Title, Status string
			Content                                             struct{ Type, Text string }
		}
	}
	if json.Unmarshal(raw, &n) != nil {
		return agent.ChatEvent{}
	}
	u := n.Update
	switch u.SessionUpdate {
	case "agent_message_chunk", "user_message_chunk":
		if u.Content.Type != "text" {
			return agent.ChatEvent{}
		}
		role := "assistant"
		if u.SessionUpdate == "user_message_chunk" {
			role = "user"
		}
		return agent.ChatEvent{Kind: "delta", Role: role, Item: u.MessageID, Text: u.Content.Text}
	case "tool_call", "tool_call_update":
		return agent.ChatEvent{Kind: "tool", Item: u.ToolCallID, Text: u.Title + " " + u.Status}
	default:
		return agent.ChatEvent{}
	}
}
func (s *session) call(ctx context.Context, method string, params any, output any) error {
	id := s.sequence.Add(1)
	key := strconv.FormatUint(id, 10)
	reply := make(chan frame, 1)
	s.mutex.Lock()
	s.replies[key] = reply
	s.mutex.Unlock()
	defer func() { s.mutex.Lock(); delete(s.replies, key); s.mutex.Unlock() }()
	if err := s.write(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.process.Done():
		return errors.New("ACP process exited")
	case result := <-reply:
		if result.Error != nil {
			return fmt.Errorf("%s: %s", method, result.Error.Message)
		}
		if output != nil {
			return json.Unmarshal(result.Result, output)
		}
		return nil
	}
}
func (s *session) Events() <-chan agent.ChatEvent { return s.events }
func (s *session) PID() int                       { return s.process.PID() }
func (s *session) Send(ctx context.Context, p agent.Prompt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.lifetime.Err(); err != nil {
		return err
	}
	if p.Model != "" || p.Effort != "" || len(p.Images) > 0 {
		return errors.New("this ACP profile accepts text using CLI defaults")
	}
	params := map[string]any{"sessionId": s.id, "prompt": []map[string]string{{"type": "text", "text": p.Text}}}
	go func() {
		if err := s.call(s.lifetime, "session/prompt", params, nil); err != nil {
			s.emit(s.lifetime, agent.ChatEvent{Kind: "error", Text: err.Error()})
			return
		}
		s.emit(s.lifetime, agent.ChatEvent{Kind: "done"})
	}()
	return nil
}
func (s *session) Interrupt(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.write(map[string]any{"method": "session/cancel", "params": map[string]string{"sessionId": s.id}})
}
func (s *session) Resolve(ctx context.Context, decision agent.Decision) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	event, known := s.pending[decision.Request]
	if !known {
		return errors.New("ACP permission is no longer pending")
	}
	var outcome map[string]string
	for _, choice := range event.Choices {
		if choice == decision.Choice {
			outcome = map[string]string{"outcome": "selected", "optionId": choice}
			break
		}
	}
	if outcome == nil {
		return errors.New("ACP approval option is invalid")
	}
	err := s.write(map[string]any{"id": json.RawMessage(decision.Request), "result": map[string]any{"outcome": outcome}})
	if err == nil {
		delete(s.pending, decision.Request)
	}
	return err
}
func (s *session) Release(ctx context.Context) error { return s.process.Release(ctx) }
func (s *session) Fork(context.Context) (string, error) {
	return "", errors.New("ACP fork is unavailable for this profile")
}
