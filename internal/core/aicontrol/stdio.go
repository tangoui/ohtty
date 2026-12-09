package aicontrol

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

const preferredVersion = "2025-11-25"

type rpcCall struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcStream struct {
	backend     Backend
	out         *json.Encoder
	writeMu     sync.Mutex
	mu          sync.Mutex
	pending     map[string]context.CancelFunc
	wg          sync.WaitGroup
	version     string
	initialized bool
	cancel      context.CancelFunc
	err         error
}

func ServeStdio(ctx context.Context, in io.Reader, out io.Writer, backend Backend) error {
	ctx, cancel := context.WithCancel(ctx)
	s := &rpcStream{backend: backend, out: json.NewEncoder(out), pending: make(map[string]context.CancelFunc), cancel: cancel}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for updates := backend.Updates(); ; {
			select {
			case <-ctx.Done():
				return
			case update, ok := <-updates:
				if !ok {
					return
				}
				if update.ListChanged {
					s.notify("notifications/resources/list_changed", nil)
				} else {
					s.notify("notifications/resources/updated", map[string]string{"uri": update.URI})
				}
			}
		}
	}()
	defer func() {
		cancel()
		s.wg.Wait()
		<-done
	}()
	type lifetimeBackend interface {
		Done() <-chan struct{}
		Err() error
	}
	var backendDone <-chan struct{}
	lifetime, _ := backend.(lifetimeBackend)
	if lifetime != nil {
		backendDone = lifetime.Done()
	}
	if closer, ok := in.(io.ReadCloser); ok {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer func() {
			// On EOF the caller has already finished with the input.
			if ctx.Err() == nil {
				stop()
			}
		}()
	}
	lines := make(chan []byte)
	scanErr := make(chan error, 1)
	go func() {
		defer close(lines)
		defer close(scanErr)

		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 4096), ipc.MaxFrame)
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			select {
			case lines <- bytes.Clone(line):
			case <-ctx.Done():
				return
			}
		}
		scanErr <- scanner.Err()
	}()
	for {
		select {
		case <-backendDone:
			cancel()
			return lifetime.Err()
		case <-ctx.Done():
			s.writeMu.Lock()
			err := s.err
			s.writeMu.Unlock()
			return err
		case line, ok := <-lines:
			if !ok {
				return <-scanErr
			}
			s.accept(ctx, line)
		}
	}
}

func (s *rpcStream) write(v any) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.err == nil {
		s.err = s.out.Encode(v)
		if s.err != nil {
			s.cancel()
		}
	}
}

func (s *rpcStream) notify(method string, params any) {
	message := struct {
		Version string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{"2.0", method, params}
	s.write(message)
}

func (s *rpcStream) respond(id json.RawMessage, result any, err *rpcError) {
	if err != nil {
		result = nil
	}
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	s.write(rpcResponse{Version: "2.0", ID: id, Result: result, Error: err})
}

func (s *rpcStream) accept(ctx context.Context, line []byte) {
	if !json.Valid(line) {
		s.respond(nil, nil, &rpcError{-32700, "parse error"})
		return
	}
	var call rpcCall
	if json.Unmarshal(line, &call) != nil || call.Version != "2.0" || call.Method == "" {
		s.respond(nil, nil, &rpcError{-32600, "invalid request"})
		return
	}
	if len(call.ID) == 0 {
		switch call.Method {
		case "notifications/initialized":
			s.initialized = s.version != ""
		case "notifications/cancelled":
			var p struct {
				ID json.RawMessage `json:"requestId"`
			}
			if json.Unmarshal(call.Params, &p) == nil {
				s.mu.Lock()
				stop := s.pending[rpcIDKey(p.ID)]
				if stop != nil {
					stop()
				}
				s.mu.Unlock()
			}
		}
		return
	}
	key := rpcIDKey(call.ID)
	if key == "" {
		s.respond(nil, nil, &rpcError{-32600, "invalid request ID"})
		return
	}
	s.mu.Lock()
	_, duplicate := s.pending[key]
	s.mu.Unlock()
	if duplicate {
		s.respond(nil, nil, &rpcError{-32600, "duplicate outstanding request ID"})
		return
	}
	if call.Method == "initialize" {
		s.initialize(ctx, call)
		return
	}
	if call.Method == "ping" {
		s.respond(call.ID, struct{}{}, nil)
		return
	}
	if !s.initialized {
		s.respond(call.ID, nil, &rpcError{-32002, "initialize the MCP session first"})
		return
	}
	if call.Method != "tools/call" && call.Method != "resources/read" {
		result, err := s.handle(ctx, call)
		s.respond(call.ID, result, err)
		return
	}
	s.mu.Lock()
	if len(s.pending) >= 16 {
		s.mu.Unlock()
		s.respond(call.ID, nil, &rpcError{-32000, "too many outstanding requests"})
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	s.pending[key] = cancel
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		result, err := s.handle(ctx, call)
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.pending, key)
		if ctx.Err() == nil {
			s.respond(call.ID, result, err)
		}
	}()
}

func rpcIDKey(id json.RawMessage) string {
	if len(id) == 0 {
		return ""
	}
	var text string
	if id[0] == '"' && json.Unmarshal(id, &text) == nil {
		return "s:" + text
	}
	if bytes.IndexAny(id, ".eE") < 0 && (id[0] == '-' || id[0] >= '0' && id[0] <= '9') {
		if string(id) == "-0" {
			return "0"
		}
		return string(id)
	}
	return ""
}

func (s *rpcStream) initialize(ctx context.Context, call rpcCall) {
	var params struct {
		Version string `json:"protocolVersion"`
	}
	if s.version != "" || json.Unmarshal(call.Params, &params) != nil || params.Version == "" {
		s.respond(call.ID, nil, &rpcError{-32602, "invalid initialize request"})
		return
	}
	if _, issue := s.request(ctx, ipc.AICall{Method: "status"}); issue != nil {
		s.respond(call.ID, nil, &rpcError{-32000, issue.Message})
		return
	}
	switch params.Version {
	case preferredVersion, "2025-06-18", "2025-03-26", "2024-11-05":
		s.version = params.Version
	default:
		s.version = preferredVersion
	}
	s.respond(call.ID, map[string]any{
		"protocolVersion": s.version,
		"serverInfo":      map[string]string{"name": "ohtty", "version": "1.0.0"},
		"capabilities": map[string]any{
			"tools":     map[string]any{},
			"resources": map[string]bool{"subscribe": true, "listChanged": true},
		},
	}, nil)
}

func (s *rpcStream) request(ctx context.Context, call ipc.AICall) (json.RawMessage, *ipc.AIResult) {
	reply, err := s.backend.Call(ctx, call)
	if err != nil {
		return nil, &ipc.AIResult{Code: "ipc", Message: err.Error()}
	}
	if reply.Code != "" {
		return nil, &reply
	}
	return reply.Data, nil
}

func toolContent(text string, failure bool) map[string]any {
	return map[string]any{"content": []map[string]string{{"type": "text", "text": text}}, "isError": failure}
}

func (s *rpcStream) handle(ctx context.Context, call rpcCall) (any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		URI       string          `json:"uri"`
	}
	if len(call.Params) != 0 && json.Unmarshal(call.Params, &p) != nil {
		return nil, &rpcError{-32602, "invalid parameters"}
	}
	send := func(request ipc.AICall) (json.RawMessage, *rpcError) {
		data, issue := s.request(ctx, request)
		if issue != nil {
			code := -32000
			if issue.Code == "not_found" {
				code = -32002
			}
			return nil, &rpcError{code, issue.Message}
		}
		return data, nil
	}
	switch call.Method {
	case "tools/list":
		if _, err := send(ipc.AICall{Method: "status"}); err != nil {
			return nil, err
		}
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		if p.Name == "" {
			return nil, &rpcError{-32602, "tool name is required"}
		}
		data, issue := s.request(ctx, ipc.AICall{Method: "tool", Tool: p.Name, Args: p.Arguments})
		if issue != nil {
			result := toolContent(fmt.Sprintf("%s · %s", issue.Code, issue.Message), true)
			if len(issue.Data) != 0 {
				result["structuredContent"] = issue.Data
			}
			return result, nil
		}
		if p.Name == "read_terminal" {
			var text struct{ Text string }
			if json.Unmarshal(data, &text) == nil {
				return toolContent(text.Text, false), nil
			}
		}
		return toolContent(string(data), false), nil
	case "resources/list":
		data, err := send(ipc.AICall{Method: "resources"})
		return map[string]any{"resources": data}, err
	case "resources/templates/list":
		if _, err := send(ipc.AICall{Method: "status"}); err != nil {
			return nil, err
		}
		template := map[string]string{"uriTemplate": "ohtty://pane/{id}/output", "name": "Terminal output", "mimeType": "text/plain"}
		return map[string]any{"resourceTemplates": []map[string]string{template}}, nil
	case "resources/read":
		data, err := send(ipc.AICall{Method: "read", URI: p.URI})
		if err != nil {
			return nil, err
		}
		text, mime := string(data), "application/json"
		if p.URI != "ohtty://sessions" {
			var output struct{ Text string }
			if json.Unmarshal(data, &output) == nil {
				text, mime = output.Text, "text/plain"
			}
		}
		return map[string]any{"contents": []map[string]string{{"uri": p.URI, "mimeType": mime, "text": text}}}, nil
	case "resources/subscribe":
		return send(ipc.AICall{Method: "subscribe", URI: p.URI})
	case "resources/unsubscribe":
		return send(ipc.AICall{Method: "unsubscribe", URI: p.URI})
	default:
		return nil, &rpcError{-32601, "method not found"}
	}
}
