package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2ENotificationPaneTarget(t *testing.T) {
	root, _, remote := workspaceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var created, right ipc.Result
	err := remote.Call(ctx, ipc.Control{Op: "create", Name: "通知定位", Dir: root, Command: model.Command{Kind: model.Shell}}, &created)
	if err != nil {
		t.Fatal(err)
	}
	err = remote.Call(ctx, ipc.Control{Op: "split", SessionID: created.SessionID, PaneID: created.PaneID, Direction: model.Across}, &right)
	if err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", created.SessionID, "--pane", right.PaneID)
	win := ohttyWindow(app)
	waitTerminalPanes(t, win, 2)
	target := win.Find(a11y.RoleTextbox, "Terminal").Last()
	target.WaitState(a11y.Focused)
	win.Type("printf 'T12 %s\\n' 'focused pane'")
	win.Press("Enter")
	target.WaitState(a11y.Focused)
	if win.Find(a11y.RoleTextbox, "Terminal").First().Node().States.Has(a11y.Focused) {
		t.Fatal("first pane stole focus from the notification target")
	}
}

func TestE2EAttentionHooksAndCommands(t *testing.T) {
	root, d, remote := workspaceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	binary := filepath.Join(root, "ohtty-hook")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, repositoryRoot)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build hook command: %v\n%s", err, out)
	}
	var shell, claude, codex ipc.Result
	for _, entry := range []struct {
		name   string
		result *ipc.Result
	}{{"Shell", &shell}, {"Claude 示例", &claude}, {"Codex 示例", &codex}} {
		if err := remote.Call(ctx, ipc.Control{Op: "create", Name: entry.name, Dir: root, Command: model.Command{Kind: model.Shell}}, entry.result); err != nil {
			t.Fatal(err)
		}
	}
	attach := func(id string) interface {
		Write([]byte) (int, error)
		Close() error
	} {
		stream, err := remote.Attach(ctx, id, true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stream.Close() })
		return stream
	}
	send := func(stream interface{ Write([]byte) (int, error) }, cmd string) {
		t.Helper()
		if _, err := stream.Write([]byte(cmd + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	runHook := func(stream interface{ Write([]byte) (int, error) }, agent string, payload any) {
		t.Helper()
		b, _ := json.Marshal(payload)
		quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
		send(stream, "printf '%s' "+quote(string(b))+" | "+quote(binary)+" notify "+agent)
	}
	wait := func(pane string, reason model.Reason) model.AttentionEvent {
		t.Helper()
		timeout := time.After(14 * time.Second)
		for {
			event := d.Attention().Latest[pane]
			if event.Reason == reason && event.Unread {
				return event
			}
			select {
			case <-timeout:
				t.Fatalf("pane %s did not reach %s, state: %+v", pane, reason, d.Attention())
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(40 * time.Millisecond):
			}
		}
	}
	claudeStream, codexStream, shellStream := attach(claude.PaneID), attach(codex.PaneID), attach(shell.PaneID)
	runHook(claudeStream, "claude", map[string]string{"hook_event_name": "PermissionRequest", "tool_name": "Bash"})
	first := wait(claude.PaneID, model.Approval)
	askUser := func(event, id string) {
		runHook(claudeStream, "claude", map[string]string{"hook_event_name": event, "tool_name": "AskUserQuestion", "tool_use_id": id})
	}
	askUser("PreToolUse", "question-one")
	if second := wait(claude.PaneID, model.Answer); second.Sequence <= first.Sequence {
		t.Fatalf("nonmonotonic %d", second.Sequence)
	}
	askUser("PostToolUse", "question-one")
	for deadline := time.Now().Add(4 * time.Second); d.Attention().Latest[claude.PaneID].Reason != ""; {
		if time.Now().After(deadline) {
			t.Fatal("AskUserQuestion PostToolUse did not clear the answer state")
		}
		time.Sleep(30 * time.Millisecond)
	}
	askUser("PreToolUse", "question-two")
	wait(claude.PaneID, model.Answer)
	runHook(codexStream, "codex", map[string]any{"type": "agent-turn-complete", "thread-id": "bad fixture id", "turn-id": "3", "last-assistant-message": "完成"})
	wait(codex.PaneID, model.Done)
	send(shellStream, "sleep 11")
	wait(shell.PaneID, model.Done)
	send(shellStream, "false")
	time.Sleep(300 * time.Millisecond)
	if e := d.Attention().Latest[shell.PaneID]; e.Reason != model.Done {
		t.Fatal("short false should not notify")
	}
	send(shellStream, "sleep 3.1; false")
	wait(shell.PaneID, model.Failure)
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", claude.SessionID, "--pane", claude.PaneID, "--appearance", appearance)
		win := ohttyWindow(app)
		win.FindContains(a11y.RoleNone, "需要处理 · 3").Wait()
		if node := win.Find(a11y.RoleButton, "Claude 示例").Wait(); !strings.Contains(node.Description, "等回答") {
			t.Fatalf("single-pane session has wrong attention state: %s", node.Description)
		}
		win.Find(a11y.RoleTextbox, "Terminal").WaitState(a11y.Focused)
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "claude-question-"+appearance+".png"))
		}
		win.Press("CmdOrCtrl+K")
		win.Find(a11y.RoleCombobox, "搜索会话").WaitState(a11y.Focused)
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "session-search-"+appearance+".png"))
		}
		win.Press("Escape")
		win.Find(a11y.RoleDialog, "命令面板").WaitGone()
		win.Find(a11y.RoleButton, "侧栏更多操作").Click()
		win.Find(a11y.RoleMenuItem, "自定义命令…").Click()
		win.Find(a11y.RoleTextbox, "自定义命令").WaitState(a11y.Focused)
		if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
			win.SaveScreenshot(filepath.Join(evidence, "phase3-custom-create-"+appearance+".png"))
		}
		win.Press("Escape")
		app.Quit()
	}
}
