package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/ohtty/internal/store"
	"github.com/tangoui/tango/sys/pty"
)

func TestToolOperationConfirmation(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var calls int
	d, err := Open(db, func(opt pty.Options) (Process, error) { calls++; return pty.Start(opt) })
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown(context.Background())
	script := filepath.Join(dir, "npm")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	login := filepath.Join(dir, "login")
	if err := os.WriteFile(login, []byte("#!/bin/sh\nprintf 'ohtty-login-path=%s\\n' \"$PATH\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", login)
	preview := d.previewTool(ipc.Control{Dir: dir, ToolRequest: agent.ToolRequest{AgentID: "gemini", Action: "install"}})
	if preview.Error != "" || calls != 0 || preview.ToolPlan == nil {
		t.Fatalf("preview=%+v calls=%d", preview, calls)
	}
	req := ipc.Control{ToolPlanID: preview.ToolPlan.ID, ToolFingerprint: "wrong"}
	if result := d.startTool(req); result.Error == "" || calls != 0 {
		t.Fatalf("started without fingerprint: %+v", result)
	}
	req.ToolFingerprint = preview.ToolPlan.Fingerprint
	result := d.startTool(req)
	if result.Error != "" || calls != 1 || result.TabID == "" {
		t.Fatalf("start=%+v calls=%d", result, calls)
	}
	retry := d.startTool(req)
	if retry.Error != "" || calls != 1 || retry.TabID != result.TabID {
		t.Fatalf("retry=%+v calls=%d", retry, calls)
	}
}

func TestToolOperationDoesNotReplay(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.inventory.close)
	prior := model.Pane{ID: "gone", Status: model.Running, Command: model.Command{Kind: model.ToolOperation, AgentName: "gemini", OperationID: "approved", Text: "安装 Gemini"}}
	d.profile = ipc.Profile{Root: dir}
	got, term := d.recoverPane(&model.Session{Dir: dir, ID: "s"}, prior)
	if term != nil || got.Status != model.Interrupted {
		t.Fatalf("cold operation: %+v term=%v", got, term)
	}
}
