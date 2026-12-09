package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
)

func TestReadOnlyChatReadsProviderHistoryBeforeAnyChatTurn(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	profile, err := chatIdentity("codex")
	if err != nil {
		t.Fatal(err)
	}
	const id = "12345678-1234-4234-8234-123456789abc"
	folder := filepath.Join(root, "sessions")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	contents := `{"type":"session_meta","payload":{"id":"12345678-1234-4234-8234-123456789abc"}}
{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"configuration"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"你好"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"你好！"}]}}
{"type":"event_msg","payload":{"type":"task_complete"}}
`
	if err := os.WriteFile(filepath.Join(folder, "rollout-fixture-"+id+".jsonl"), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	conversation := model.Conversation{Key: model.ConversationKey{AgentID: "codex", NativeID: id, ProfileID: profile}}
	first, err := readTerminalTranscript(conversation, 0, 1, i18n.Chinese)
	if err != nil || !first.More || len(first.Events) != 1 || first.Events[0].Text != "你好" {
		t.Fatalf("first page = %+v, error = %v", first, err)
	}
	second, err := readTerminalTranscript(conversation, first.Cursor, 1, i18n.Chinese)
	if err != nil || second.More || len(second.Events) != 1 || second.Events[0].Text != "你好！" {
		t.Fatalf("second page = %+v, error = %v", second, err)
	}
	if got := transcriptComposerState(conversation); got != terminalComposerIdle {
		t.Fatalf("confirmed completed turn reported composer state %d", got)
	}
}
