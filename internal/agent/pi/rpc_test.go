package pi

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tangoui/ohssh/internal/agent"
)

func TestPiRPCUpdates(t *testing.T) {
	got := decodeEvent(json.RawMessage(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"fixture"}}`))
	if got.Kind != "delta" || got.Text != "fixture" {
		t.Fatalf("%+v", got)
	}
	if got = decodeEvent(json.RawMessage(`{"type":"agent_end","messages":[]}`)); got.Kind != "done" {
		t.Fatalf("%+v", got)
	}
}

func TestPiExactResumeAndWriterRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("script fixture uses a POSIX executable")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 runs the RPC fixture")
	}
	directory := t.TempDir()
	session := filepath.Join(directory, "session.jsonl")
	executable := filepath.Join(directory, "pi")
	const script = `
import json,sys
assert sys.argv[1:4]==["--mode","rpc","--session"]
def write(frame):
    print(json.dumps(frame),flush=True)
for line in sys.stdin:
    request=json.loads(line)
    command=request["type"]
    reply={"type":"response","id":request["id"],"command":command,"success":True}
    if command=="get_state":
        reply["data"]={"sessionFile":sys.argv[4],"sessionId":"pi-fixture"}
    write(reply)
    if command=="prompt":
        write({"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"fixture reply"}})
        write({"type":"agent_end"})
`
	if err = os.WriteFile(executable, []byte("#!"+python+"\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	// Bound the full fixture lifecycle while allowing for subprocess scheduling in parallel test runs.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	run, err := (Adapter{}).Open(ctx, agent.StartRequest{Instance: agent.Instance{AgentID: "pi", Path: executable},
		Directory: directory, ResumeExact: session, Trusted: true})
	if err != nil {
		t.Fatal(err)
	}
	event := func() agent.ChatEvent {
		t.Helper()
		select {
		case value, open := <-run.Events():
			if !open {
				t.Fatal("RPC events closed before delivery")
			}
			return value
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return agent.ChatEvent{}
		}
	}
	if got := event(); got.Kind != "session" || got.Text != session {
		t.Fatalf("identity: %+v", got)
	}
	if err = run.Send(ctx, agent.Prompt{ClientID: "fixture", Text: "fixture input"}); err != nil {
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
	select {
	case _, open := <-run.Events():
		if open {
			t.Fatal("received a provider event after release")
		}
	case <-ctx.Done():
		t.Fatal("provider events still open after release")
	}
}
