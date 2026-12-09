package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestAIAuditRotatesFullFileAndReadsNewestAfterRestart(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "ai-audit")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	path := filepath.Join(dir, now.Format(aiAuditDate)+".jsonl")
	if err := os.WriteFile(path, make([]byte, (4<<20)+1), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"first", "second"} {
		new(aiAudit).log(root, ipc.AIAuditEntry{At: now, Tool: tool})
	}
	result := new(aiAudit).recent(root, now)
	if len(result) != 2 || result[0].Tool != "second" || result[1].Tool != "first" {
		t.Fatalf("rotated audit entries: %+v", result)
	}
}

func TestAIAuditResourceReadUsesRequestedPane(t *testing.T) {
	d := openAITestDaemon(t, t.TempDir())
	now := time.Now()
	p := aiPrincipal{aiSource: aiSource{pane: "caller"}}
	d.auditAICall(now, p, ipc.AICall{Method: "read", URI: "ohtty://pane/requested/output"}, ipc.AIResult{})
	entries := d.aiWrite.audit.recent(d.store.Directory(), now)
	if len(entries) != 1 || entries[0].Target != "requested" {
		t.Fatalf("audit resource target: %+v", entries)
	}
}
