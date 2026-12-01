package codex

import (
	"encoding/json"
	"testing"
)

func TestCodexConfigWarningIsNotice(t *testing.T) {
	event := decode(message{Method: "configWarning", Params: []byte(`{"summary":"Codex configuration warning","details":"Details"}`)})
	if event.Kind != "notice" || event.Text != "Codex configuration warning" || event.Detail != "Details" || event.Role != "" {
		t.Fatalf("warning rendered as a conversation event: %+v", event)
	}
}

func TestCodexAppServerResumeAndApproval(t *testing.T) {
	frame := message{Method: "item/commandExecution/requestApproval", ID: json.RawMessage("17"), Params: json.RawMessage(`{"turnId":"turn","itemId":"item","command":"go test ./...","availableDecisions":["accept","decline"]}`)}
	event := decode(frame)
	if event.Kind != "approval" || event.Request != "17" || event.Text != "go test ./..." || len(event.Choices) != 2 {
		t.Fatalf("decode: %+v", event)
	}
	frame = message{Method: "item/agentMessage/delta", Params: json.RawMessage(`{"turnId":"turn","itemId":"msg","delta":"hello"}`)}
	if event := decode(frame); event.Kind != "delta" || event.Item != "msg" || event.Text != "hello" {
		t.Fatalf("delta: %+v", event)
	}
}
