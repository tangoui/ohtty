package aicontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

type testBackend struct{}

func (testBackend) Call(_ context.Context, call ipc.AICall) (ipc.AIResult, error) {
	if call.Tool == "list_sessions" {
		return ipc.AIResult{Data: json.RawMessage(`{"sessions":[]}`)}, nil
	}
	return ipc.AIResult{Data: json.RawMessage(`{}`)}, nil
}

func (testBackend) Updates() <-chan ipc.AIUpdate { return nil }

func TestMCPInitialize(t *testing.T) {
	input, writer := io.Pipe()
	var output bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- ServeStdio(t.Context(), input, &output, testBackend{}) }()
	_, err := io.WriteString(writer, `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"1"},"capabilities":{}}}`+"\n")
	if err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"id":"init"`, `"protocolVersion":"2025-11-25"`, `"subscribe":true`} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("missing %s in %s", want, output.String())
		}
	}
}

func TestCTLToolParity(t *testing.T) {
	var out, stderr bytes.Buffer
	if code := RunCLI(t.Context(), []string{"list", "--json"}, &out, &stderr, testBackend{}); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if strings.TrimSpace(out.String()) != `{"sessions":[]}` {
		t.Fatalf("wrong CLI output: %s", out.String())
	}
}

func TestMCPErrorOmitsResult(t *testing.T) {
	var output bytes.Buffer
	stream := &rpcStream{out: json.NewEncoder(&output)}
	stream.respond(json.RawMessage("1"), struct{}{}, &rpcError{-32000, "daemon refused request"})
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(output.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if fields["error"] == nil || fields["result"] != nil {
		t.Fatalf("invalid error response: %s", output.String())
	}
}

type blockingTestBackend struct {
	testBackend
	started chan struct{}
}

func (b blockingTestBackend) Call(ctx context.Context, _ ipc.AICall) (ipc.AIResult, error) {
	close(b.started)
	<-ctx.Done()
	return ipc.AIResult{}, ctx.Err()
}

func TestMCPCancelSuppressesOutstandingReply(t *testing.T) {
	var output bytes.Buffer
	backend := blockingTestBackend{started: make(chan struct{})}
	s := &rpcStream{out: json.NewEncoder(&output), backend: backend,
		pending: make(map[string]context.CancelFunc), initialized: true}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.accept(ctx, []byte(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"wait_for"}}`))
	<-backend.started
	s.accept(ctx, []byte(`{"jsonrpc":"2.0","id":7,"method":"ping"}`))
	s.accept(ctx, []byte(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`))
	s.wg.Wait()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(output.Bytes(), &fields); err != nil || string(fields["id"]) != "null" || fields["error"] == nil {
		t.Fatalf("expected only an uncorrelated duplicate-ID error: %s", output.String())
	}
}
