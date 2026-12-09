package claude

import (
	"encoding/json"
	"testing"
)

func TestClaudeStreamResumeAndQuestions(t *testing.T) {
	frame := json.RawMessage(`{"type":"control_request","request_id":"q1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Choose workspace","options":[{"label":"App"},{"label":"Library"}],"multiSelect":true}]}}}`)
	event := decode(frame)
	if event.Kind != "question" || event.Request != "q1" || len(event.Questions) != 1 || !event.Questions[0].Multiple {
		t.Fatalf("decode: %+v", event)
	}
	frame = json.RawMessage(`{"type":"system","subtype":"init","session_id":"conversation"}`)
	if event := decode(frame); event.Kind != "session" || event.Text != "conversation" {
		t.Fatalf("identity: %+v", event)
	}
}
