package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
)

func TestACPAuthenticationRequiredOnOpen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses an executable script fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is used by the ACP fixture")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "qwen")
	script := `
import json,sys
for line in sys.stdin:
    req=json.loads(line)
    result={"jsonrpc":"2.0","id":req["id"]}
    if req["method"]=="initialize":
        result["result"]={"protocolVersion":1,"agentCapabilities":{"loadSession":True}}
    else:
        assert req["method"] in ("session/new", "session/load")
        result["error"]={"code": -32000, "message":"Localised auth error"}
    print(json.dumps(result),flush=True)
`
	if err := os.WriteFile(path, []byte("#!"+python+"\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, resume := range []string{"", "native-fixture"} {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		_, err := (Adapter{}).Open(ctx, agent.StartRequest{Instance: agent.Instance{AgentID: "qwen-code", Path: path}, Directory: dir, ResumeExact: resume, Trusted: true})
		cancel()
		if !errors.Is(err, ErrAuthenticationRequired) {
			t.Errorf("resume %q: expected authentication required, got %v", resume, err)
		}
	}
}

func TestACPProviderUpdates(t *testing.T) {
	providers := map[string]string{"opencode": "acp", "opencode2": "acp", "qwen-code": "--acp", "kimi": "acp", "copilot": "--acp"}
	for name, flag := range providers {
		if invocation[name] != flag {
			t.Fatalf("%s invocation %q", name, invocation[name])
		}
	}
	event := updateEvent(json.RawMessage(`{"sessionId":"native","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"}}}`))
	if event.Kind != "delta" || event.Text != "hello" {
		t.Fatalf("%+v", event)
	}
}

func TestACPExactResumeAndWriterRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses an executable script fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is used by the ACP fixture")
	}
	for _, id := range []agent.ID{"opencode", "opencode2", "qwen-code", "kimi", "copilot"} {
		t.Run(string(id), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "acp-agent")
			script := `
import json,sys
assert sys.argv[1] in ("acp","--acp")
def write(value):
    print(json.dumps(value),flush=True)
for line in sys.stdin:
    req=json.loads(line)
    method=req.get("method")
    if method=="initialize":
        value={"protocolVersion":1,"agentCapabilities":{"loadSession":True}}
    elif method=="session/load":
        assert req["params"]["sessionId"]=="native-fixture"
        value={}
    elif method=="session/prompt":
        write({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"native-fixture","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fixture reply"}}}})
        value={"stopReason":"end_turn"}
    else:
        raise RuntimeError(method)
    write({"jsonrpc":"2.0","id":req["id"],"result":value})
`
			if err := os.WriteFile(path, []byte("#!"+python+"\n"+script), 0700); err != nil {
				t.Fatal(err)
			}
			// Bound the full fixture lifecycle while allowing for subprocess scheduling in parallel test runs.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			run, err := (Adapter{}).Open(ctx, agent.StartRequest{Instance: agent.Instance{AgentID: id, Path: path}, Directory: dir, ResumeExact: "native-fixture", Trusted: true})
			if err != nil {
				t.Fatal(err)
			}
			event := func() agent.ChatEvent {
				t.Helper()
				select {
				case value := <-run.Events():
					return value
				case <-ctx.Done():
					t.Fatal(ctx.Err())
					return agent.ChatEvent{}
				}
			}
			if got := event(); got.Kind != "session" || got.Text != "native-fixture" {
				t.Fatalf("identity: %+v", got)
			}
			if err = run.Send(ctx, agent.Prompt{Text: "fixture prompt"}); err != nil {
				t.Fatal(err)
			}
			if got := event(); got.Kind != "delta" || got.Text != "fixture reply" {
				t.Fatalf("reply: %+v", got)
			}
			if got := event(); got.Kind != "done" {
				t.Fatalf("completion: %+v", got)
			}
			if err = run.Release(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
