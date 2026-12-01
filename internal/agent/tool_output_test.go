package agent

import (
	"encoding/json"
	"testing"
)

func TestToolCardsExposeCommandsAndResults(t *testing.T) {
	for _, tt := range []struct{ name, input, want string }{
		{"exec", `"text(await tools.exec_command({cmd:\"printf TOOL_CHECK\"}))"`, "printf TOOL_CHECK"},
		{"exec_command", `"{\"cmd\":\"pwd\"}"`, "pwd"},
		{"Read", `{"file_path":"notes.md"}`, "Read notes.md"},
		{"Bash", `{"command":"printf hello"}`, "printf hello"},
	} {
		if got := ToolCallLabel(tt.name, json.RawMessage(tt.input)); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
	got, code := ToolOutput(json.RawMessage(`[{"type":"text","text":"Script completed\nWall time 0.2 seconds\nOutput:\n\n{\"chunk_id\":\"abc\",\"exit_code\":0,\"output\":\"TOOL_CHECK\"}"}]`))
	if got != "TOOL_CHECK" || code == nil || *code != 0 {
		t.Fatalf("Codex result = %q, exit code = %v", got, code)
	}
	got, code = ToolOutput(json.RawMessage(`"Exit code: 42\nmessage"`))
	if code == nil || *code != 42 || got == "" {
		t.Fatalf("Claude result = %q, exit code = %v", got, code)
	}
}
