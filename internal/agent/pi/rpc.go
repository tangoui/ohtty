package pi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
)

type Adapter struct{}

func (Adapter) Capabilities() agent.Capabilities { return agent.Capabilities{} }

type run struct {
	process *agent.JSONProcess
	events  chan agent.ChatEvent
	mu      sync.Mutex
	replies map[string]chan response
}

type response struct {
	ID, Type, Error string
	Success         bool
	Data            struct{ SessionID, SessionFile string }
}

func (Adapter) Open(ctx context.Context, request agent.StartRequest) (agent.Run, error) {
	if request.Instance.AgentID != "pi" || !request.Trusted {
		return nil, errors.New("Pi RPC needs a trusted workspace")
	}
	args := []string{"--mode", "rpc"}
	if request.ResumeExact != "" {
		if !filepath.IsAbs(request.ResumeExact) || filepath.Ext(request.ResumeExact) != ".jsonl" {
			return nil, errors.New("Pi resumes using an exact session file")
		}
		args = append(args, "--session", request.ResumeExact)
	}
	lifetime, cancel := context.WithCancel(ctx)
	process, err := agent.StartJSONProcess(lifetime, request, args)
	if err != nil {
		cancel()
		return nil, err
	}
	r := &run{process: process, events: make(chan agent.ChatEvent, 256), replies: make(map[string]chan response)}
	ready := make(chan agent.ChatEvent, 1)
	go func() {
		defer cancel()
		defer close(r.events)
		process.Read(func(raw json.RawMessage) {
			select {
			case identity := <-ready:
				r.events <- identity
			default:
			}
			var message response
			if json.Unmarshal(raw, &message) != nil {
				return
			}
			if message.Type == "response" {
				r.mu.Lock()
				reply := r.replies[message.ID]
				r.mu.Unlock()
				if reply != nil {
					select {
					case reply <- message:
					default:
					}
				}
				return
			}
			event := decodeEvent(raw)
			if event.Kind != "" {
				event.ID = rand.Text()
				select {
				case r.events <- event:
				case <-lifetime.Done():
				}
			}
		})
	}()
	handshake, stop := context.WithTimeout(ctx, 25*time.Second)
	defer stop()
	state, err := r.call(handshake, "get_state", nil)
	if err != nil {
		cancel()
		return nil, err
	}
	native := state.Data.SessionFile
	if request.ResumeExact != "" && native != request.ResumeExact {
		cancel()
		return nil, errors.New("Pi reported a different session file")
	}
	if native == "" {
		native = state.Data.SessionID
	}
	if native == "" {
		cancel()
		return nil, errors.New("Pi did not report a session identity")
	}
	// The start of the session is forwarded before the next provider notification.
	ready <- agent.ChatEvent{ID: "pi-session:" + rand.Text(), Kind: "session", Text: native}
	return &withIdentity{run: r, identity: ready}, nil
}

// withIdentity drains the initial identity even when the provider is otherwise idle.
type withIdentity struct {
	*run
	identity chan agent.ChatEvent
	once     sync.Once
	out      chan agent.ChatEvent
}

func (r *withIdentity) Events() <-chan agent.ChatEvent {
	r.once.Do(func() {
		r.out = make(chan agent.ChatEvent, 256)
		go func() {
			defer close(r.out)
			select {
			case event := <-r.identity:
				r.out <- event
			default:
			}
			for event := range r.run.events {
				r.out <- event
			}
		}()
	})
	return r.out
}

func (r *run) call(ctx context.Context, kind string, fields map[string]any) (response, error) {
	var empty response
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if fields == nil {
		fields = make(map[string]any)
	}
	id := rand.Text()
	fields["id"], fields["type"] = id, kind
	reply := make(chan response, 1)
	r.mu.Lock()
	r.replies[id] = reply
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.replies, id); r.mu.Unlock() }()
	if err := r.process.Write(fields); err != nil {
		return empty, err
	}
	select {
	case <-ctx.Done():
		return empty, ctx.Err()
	case <-r.process.Done():
		return empty, errors.New("Pi exited")
	case packet := <-reply:
		if !packet.Success {
			return empty, errors.New(packet.Error)
		}
		return packet, nil
	}
}
func (r *run) PID() int                       { return r.process.PID() }
func (r *run) Events() <-chan agent.ChatEvent { return r.events }
func (r *run) Send(ctx context.Context, p agent.Prompt) error {
	if p.Model != "" || p.Effort != "" || len(p.Images) > 0 {
		return errors.New("Pi preview accepts text using the CLI defaults")
	}
	_, err := r.call(ctx, "prompt", map[string]any{"message": p.Text})
	return err
}
func (r *run) Interrupt(ctx context.Context) error { _, err := r.call(ctx, "abort", nil); return err }
func (r *run) Resolve(context.Context, agent.Decision) error {
	return errors.New("Pi approvals are not available in this client")
}
func (r *run) Release(ctx context.Context) error { return r.process.Release(ctx) }
func (r *run) Fork(context.Context) (string, error) {
	return "", errors.New("Pi fork is unavailable in this profile")
}

func decodeEvent(raw json.RawMessage) agent.ChatEvent {
	var packet struct {
		Type                  string
		AssistantMessageEvent struct{ Type, Delta string }
	}
	if json.Unmarshal(raw, &packet) != nil {
		return agent.ChatEvent{}
	}
	if packet.Type == "message_update" && packet.AssistantMessageEvent.Type == "text_delta" {
		return agent.ChatEvent{Kind: "delta", Role: "assistant", Item: "pi-assistant", Text: packet.AssistantMessageEvent.Delta}
	}
	if packet.Type == "agent_end" {
		return agent.ChatEvent{Kind: "done"}
	}
	return agent.ChatEvent{}
}
