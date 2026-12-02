package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EChatInSplit(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			testAIChatRoundTrip(t, "claude", aiChatTestOptions{handoffOnly: true, splitTheme: theme})
		})
	}
}

func testChatInSplit(t *testing.T, root string, profile ipc.Profile, remote *client.Client, created ipc.Result, conversation string, generation uint64, theme string) {
	t.Helper()
	call := func(req ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		var result ipc.Result
		if err := remote.Call(ctx, req, &result); err != nil {
			t.Fatalf("%s: %v", req.Op, err)
		}
		return result
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = remote.Call(ctx, ipc.Control{Op: "shutdownAll"}, nil)
	})
	hold := filepath.Join(root, "hold-terminal")
	if err := os.WriteFile(hold, nil, 0600); err != nil {
		t.Fatal(err)
	}
	sid := created.SessionID
	call(ipc.Control{Op: "renameSession", SessionID: sid, Name: "四分屏"})
	var terminal ipc.Result
	if theme == "dark" {
		terminal = call(ipc.Control{Op: "createTab", SessionID: sid, Command: model.Command{Kind: model.Shell}})
	} else {
		terminal = call(ipc.Control{Op: "chatToTerminal", SessionID: sid, TabID: created.TabID,
			Chat: ipc.ChatRequest{ConversationID: conversation, Generation: generation}})
	}
	// Start with the terminal layout alone.
	call(ipc.Control{Op: "closeTabs", SessionID: sid, IDs: []string{created.TabID}})
	if theme == "dark" {
		stream, err := remote.Attach(t.Context(), terminal.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Write([]byte("claude --resume " + mockChatThread + "\r")); err != nil {
			stream.Close()
			t.Fatal(err)
		}
		requirePTYText(t, stream, "Working (esc to interrupt)")
		stream.Close()
	}
	split := func(pane string, direction model.Direction) string {
		return call(ipc.Control{Op: "split", SessionID: sid, PaneID: pane, Direction: direction}).PaneID
	}
	right := split(terminal.PaneID, model.Across)
	leftBottom := split(terminal.PaneID, model.Down)
	rightBottom := split(right, model.Down)
	before := call(ipc.Control{Op: "list"}).State.Session(sid)
	pids := func() [3]int {
		t.Helper()
		var result [3]int
		for i, pane := range []string{right, leftBottom, rightBottom} {
			endpoint := ipc.HostProfile(profile, pane)
			data, err := os.ReadFile(filepath.Join(root, endpoint.Socket+".state"))
			if err != nil {
				t.Fatal(err)
			}
			var snapshot ipc.HostState
			if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.PID <= 0 || snapshot.Exited {
				t.Fatalf("shell %s snapshot: %+v, %v", pane, snapshot, err)
			}
			result[i] = snapshot.PID
		}
		return result
	}
	wantPIDs := pids()

	waitForAgent := func(pane string) {
		t.Helper()
		stream, err := remote.Attach(t.Context(), pane, false)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		requirePTYText(t, stream, "FIXTURE TERMINAL "+mockChatThread)
	}
	waitForAgent(terminal.PaneID)
	call(ipc.Control{Op: "resizeSplit", SessionID: sid, NodeID: before.Tab(terminal.TabID).Root.ID, Ratio: .37})
	before = call(ipc.Control{Op: "list"}).State.Session(sid)
	app := automation.LaunchOptions(t, repositoryRoot, automation.Options{
		Args: []string{"--data-dir", root, "--session", sid, "--appearance", theme},
		Env:  []string{"HOME=" + root, "CLAUDE_CONFIG_DIR=" + filepath.Join(root, "claude-home"), "CODEX_HOME=" + filepath.Join(root, "codex-home")},
	})
	win := ohttyWindow(app)
	win.Find(a11y.RoleButton, "展开 四分屏").Click()
	win.Find(a11y.RoleTab, "分屏终端").Wait()
	counts := func() [2]int {
		var result [2]int
		for _, node := range win.Nodes() {
			if node.Role == a11y.RoleTab {
				result[0]++
			}
			if node.Role == a11y.RoleButton && (strings.HasPrefix(node.Name, "分屏 ") || strings.HasPrefix(node.Name, "标签页 ")) {
				result[1]++
			}
		}
		return result
	}
	wantCounts := counts()
	check := func(surface string) string {
		t.Helper()
		state := call(ipc.Control{Op: "list"}).State
		session := state.Session(sid)
		tab := session.Tab(terminal.TabID)
		if tab == nil || len(session.Tabs) != len(before.Tabs) {
			t.Fatalf("%s created a separate chat tab: %+v", surface, session.Tabs)
		}
		wantRoot := before.Tab(terminal.TabID).Root
		first := tab.Root.First.First.PaneID
		original := wantRoot.First.First.PaneID
		tab.Root.First.First.PaneID = original
		if !reflect.DeepEqual(tab.Root, wantRoot) {
			t.Fatalf("%s changed the split tree: %v", surface, tab.Root.Leaves())
		}
		if entry := state.Conversations[conversation]; entry.Owner.Surface != surface || entry.Key.NativeID != mockChatThread ||
			surface == "terminal" && entry.Owner.Instance != first {
			t.Fatalf("%s did not retain the writer and native ID: %+v", surface, entry)
		}
		if got := pids(); got != wantPIDs {
			t.Fatalf("shell PIDs changed from %v to %v", wantPIDs, got)
		}
		if got := counts(); got != wantCounts {
			t.Fatalf("tab/sidebar counts changed from %v to %v", wantCounts, got)
		}
		return first
	}
	win.Find(a11y.RoleRadio, "聊天").First().Click()
	win.FindContains(a11y.RoleText, "正在工作或等待输入").Wait()
	win.Find(a11y.RoleTextbox, "聊天消息").WaitState(a11y.Disabled)
	check("terminal")
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	// Wait for the fixture's prompt to reach the PTY before retrying.
	stream, err := remote.Attach(t.Context(), terminal.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	requirePTYText(t, stream, "❯")
	stream.Close()
	win.Find(a11y.RoleButton, "重试").Click()
	win.Find(a11y.RoleGroup, "编辑消息").Wait()
	check("chat")
	win.Find(a11y.RoleTextbox, "聊天消息").Click()
	win.Type("在原分屏继续对话")
	win.Find(a11y.RoleButton, "发送").Click()
	win.FindContains(a11y.RoleParagraph, "FIXTURE CHAT").Wait()
	win.Find(a11y.RoleButton, "模型和推理强度").Click()
	picker := win.Find(a11y.RoleDialog, "模型和推理强度")
	picker.Wait()
	win.Press("Escape")
	picker.WaitGone()
	if evidence := os.Getenv("OHTTY_T50_EVIDENCE"); evidence != "" {
		win.SaveScreenshot(filepath.Join(evidence, "t50-split-chat-"+theme+".png"))
	}
	win.Find(a11y.RoleRadio, "终端").Last().WithoutState(a11y.Disabled).Click()
	win.Find(a11y.RoleRadio, "终端").First().WaitState(a11y.Checked)
	waitForAgent(check("terminal"))
}
