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

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

// Opt in explicitly. This sends a small test turn on the current CLI login.
func TestE2ERealChatHandoff(t *testing.T) {
	provider := agent.ID(os.Getenv("OHTTY_REAL_CHAT_PROVIDER"))
	if provider != "claude" && provider != "codex" {
		t.Skip("set OHTTY_REAL_CHAT_PROVIDER to claude or codex for an authorized live test")
	}
	if _, err := exec.LookPath(string(provider)); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("", "oh-real-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	cwd := t.TempDir()
	t.Logf("isolated workspace %s", cwd)
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "ohtty")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "tango_dev", "-o", bin, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build ohtty: %v\n%s", err, output)
	}
	service := exec.Command(bin, "daemon", "--data-dir", root)
	service.Stderr = os.Stderr
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() { _ = service.Wait(); close(stopped) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if control, err := client.Dial(ctx, profile); err == nil {
			_ = control.Call(ctx, ipc.Control{Op: "shutdownAll"}, nil)
			control.Close()
		}
		select {
		case <-stopped:
		case <-ctx.Done():
			_ = service.Process.Kill()
			<-stopped
		}
	})
	wait := func(label string, limit time.Duration, condition func() bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for !condition() {
			select {
			case <-ctx.Done():
				t.Fatalf("%s: %v", label, ctx.Err())
			case <-ticker.C:
			}
		}
	}
	var remote *client.Client
	wait("daemon startup", 25*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		remote, err = client.Dial(ctx, profile)
		return err == nil
	})
	defer remote.Close()
	call := func(request ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		var result ipc.Result
		if err := remote.Call(ctx, request, &result); err != nil {
			t.Fatalf("%s: %v", request.Op, err)
		}
		return result
	}
	manual := os.Getenv("OHTTY_REAL_CHAT_SHELL") != ""
	command := model.Command{Kind: model.AgentTool, AgentName: provider}
	if manual {
		command = model.Command{Kind: model.Shell}
	}
	created := call(ipc.Control{Op: "create", Dir: cwd, Command: command})
	attach := func(pane string) *client.Stream {
		t.Helper()
		s, err := remote.Attach(t.Context(), pane, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	terminal := attach(created.PaneID)
	input := func(s *client.Stream, text string) {
		t.Helper()
		if _, err := s.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if manual {
		time.Sleep(time.Second)
		input(terminal, string(provider))
		time.Sleep(300 * time.Millisecond)
		input(terminal, "\r")
	}
	// Let interactive setup finish before sending the sole terminal turn.
	ready := []string{"Claude Code", "Codex"}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	var output strings.Builder
	trusted := false
	for {
		frame, err := terminal.Next(ctx)
		if err != nil {
			t.Fatalf("interactive %s did not start: %v", provider, err)
		}
		if frame.Kind != ipc.Output && frame.Kind != ipc.ReplayChunk {
			continue
		}
		output.Write(frame.Payload)
		screen := output.String()
		if !trusted && (strings.Contains(screen, "trust this folder") || strings.Contains(screen, "trust the contents")) {
			input(terminal, "\r")
			trusted = true
			continue
		}
		if strings.Contains(screen, ready[0]) || strings.Contains(screen, ready[1]) {
			break
		}
	}
	firstPrompt := "Reply exactly OK_TERMINAL. Do not use tools."
	if os.Getenv("OHTTY_REAL_CHAT_TOOLS") != "" {
		firstPrompt = "Run the shell command exactly: printf TOOL_CHECK. Then reply exactly OK_TERMINAL."
	}
	time.Sleep(2 * time.Second)
	input(terminal, firstPrompt)
	time.Sleep(450 * time.Millisecond)
	input(terminal, "\r")
	var terminalID string
	wait("terminal assistant reply saved to provider transcript", 75*time.Second, func() bool {
		terminalID = realChatTranscriptID(provider, cwd, "OK_TERMINAL")
		return terminalID != ""
	})
	t.Logf("%s first terminal turn native ID %s", provider, terminalID)
	readonly := call(ipc.Control{Op: "terminalToChat", SessionID: created.SessionID, PaneID: created.PaneID,
		Chat: ipc.ChatRequest{ClientID: "real-terminal-to-chat", Trusted: true}})
	chatTab := readonly.State.Session(readonly.SessionID).Tab(readonly.TabID)
	entry := readonly.State.Conversations[chatTab.ConversationID]
	if entry.Key.NativeID != terminalID || entry.Owner.Surface != "terminal" {
		pane := readonly.State.Session(created.SessionID).Pane(created.PaneID)
		t.Fatalf("read-only identity original=%s actual=%s pane=%s started=%v owner=%s candidates=%d",
			terminalID, entry.Key.NativeID, pane.AgentID, pane.AgentStartedAt, entry.Owner.Surface, len(readonly.ChatCandidates))
	}
	history := func() ipc.Result {
		return call(ipc.Control{Op: "chatHistory", Chat: ipc.ChatRequest{ConversationID: entry.ID}})
	}
	wait("terminal reply visible before takeover", 15*time.Second, func() bool {
		for _, event := range history().Chat.TerminalEvents {
			if event.Role == "assistant" && strings.Contains(event.Text, "OK_TERMINAL") {
				return true
			}
		}
		return false
	})
	evidence := os.Getenv("OHTTY_EVIDENCE")
	screenshots := os.Getenv(automation.EnvE2E) != "" && evidence != ""
	openWindow := func(appearance string) (*automation.App, *automation.Window) {
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", created.SessionID, "--appearance", appearance)
		return app, ohttyWindow(app)
	}
	save := func(window *automation.Window, stage, appearance string) {
		window.SaveScreenshot(filepath.Join(evidence, "t32-"+string(provider)+"-"+stage+"-"+appearance+".png"))
	}
	if screenshots {
		for _, appearance := range []string{"light", "dark"} {
			app, window := openWindow(appearance)
			window.FindContains(a11y.RoleNone, "OK_TERMINAL").Wait()
			if os.Getenv("OHTTY_REAL_CHAT_TOOLS") != "" {
				window.FindContains(a11y.RoleButton, "printf TOOL_CHECK").Click()
				window.FindContains(a11y.RoleParagraph, "TOOL_CHECK").Wait()
			}
			save(window, "before", appearance)
			app.Quit()
		}
	}
	time.Sleep(2 * time.Second)
	result := call(ipc.Control{Op: "terminalToChat", SessionID: created.SessionID, PaneID: created.PaneID,
		Chat: ipc.ChatRequest{ClientID: "real-takeover", ConversationID: entry.ID, Trusted: true, Takeover: true}})
	entry = result.State.Conversations[chatTab.ConversationID]
	if entry.Key.NativeID != terminalID || entry.Owner.Surface != "chat" || result.TabID != chatTab.ID {
		source := result.State.Session(created.SessionID).Pane(created.PaneID)
		t.Fatalf("takeover result: original=%s resulting=%s owner=%s sameTab=%t source=%s: %s",
			terminalID, entry.Key.NativeID, entry.Owner.Surface, result.TabID == chatTab.ID, source.Status, entry.PendingHandoff.Problem)
	}
	t.Logf("%s terminal → chat native ID %s", provider, entry.Key.NativeID)
	if result.ChatHost != nil {
		t.Logf("resumed through original Codex server: %t", result.ChatHost.SharedServer)
	}
	hasAssistant := func(history ipc.Result, marker string) bool {
		for _, event := range history.Chat.Events {
			if event.Role == "assistant" && strings.Contains(event.Text, marker) {
				return true
			}
		}
		return false
	}
	wait("original assistant reply in chat", 30*time.Second, func() bool { return hasAssistant(history(), "OK_TERMINAL") })
	call(ipc.Control{Op: "chatSend", Chat: ipc.ChatRequest{ConversationID: entry.ID, Generation: entry.Owner.Generation,
		ClientID: "real-chat-turn", Text: "Reply exactly OK_CHAT. Do not use tools."}})
	wait("second assistant reply on the same ID", 75*time.Second, func() bool {
		current := history()
		return current.ChatHost != nil && current.ChatHost.NativeID == entry.Key.NativeID && !current.ChatHost.Working && hasAssistant(current, "OK_CHAT")
	})
	var back ipc.Result
	if screenshots {
		for _, appearance := range []string{"light", "dark"} {
			app, window := openWindow(appearance)
			window.Find(a11y.RoleTab, "").First().Click()
			window.Find(a11y.RoleButton, "前往聊天").Wait()
			returnButton := window.Find(a11y.RoleButton, "在终端里接回")
			returnButton.Wait()
			if window.Find(a11y.RoleButton, "在原目录重新启动").Count() != 0 {
				t.Fatal("source tab showed the generic restart action")
			}
			if manual {
				window.Find(a11y.RoleTextbox, "Terminal").Wait()
			} else {
				window.Find(a11y.RoleText, "可以在聊天中继续这段对话").Wait()
			}
			save(window, "source", appearance)
			if appearance == "dark" {
				returnButton.Click()
				wait("return button reopened the original conversation", 25*time.Second, func() bool {
					back = call(ipc.Control{Op: "list"})
					current := back.State.Conversations[entry.ID]
					if current.Owner.Surface != "terminal" || current.Owner.Instance == created.PaneID {
						return false
					}
					back.SessionID, back.PaneID = result.SessionID, current.Owner.Instance
					return true
				})
				requirePTYText(t, attach(back.PaneID), "OK_TERMINAL", "OK_CHAT")
				waitTerminalText(t, window, "OK_CHAT")
				save(window, "returned", appearance)
			}
			app.Quit()
		}
		app, window := openWindow("light")
		window.Find(a11y.RoleTextbox, "Terminal").Wait()
		waitTerminalText(t, window, "OK_CHAT")
		save(window, "returned", "light")
		app.Quit()
	} else {
		back = call(ipc.Control{Op: "chatToTerminal", SessionID: result.SessionID, TabID: result.TabID,
			Chat: ipc.ChatRequest{ClientID: "real-chat-to-terminal", ConversationID: entry.ID, Generation: entry.Owner.Generation}})
	}

	pane := back.State.Session(back.SessionID).Pane(back.PaneID)
	if pane.AgentID != entry.Key.NativeID || pane.ConversationID != entry.ID {
		t.Fatalf("chat returned to a different terminal identity")
	}
	t.Logf("%s chat → terminal native ID %s", provider, pane.AgentID)
	requirePTYText(t, attach(back.PaneID), "OK_TERMINAL", "OK_CHAT")
}

func realChatTranscriptID(provider agent.ID, cwd, marker string) string {
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	var paths []string
	if provider == "claude" {
		root := os.Getenv("CLAUDE_CONFIG_DIR")
		if root == "" {
			root = filepath.Join(home, ".claude")
		}
		for _, dir := range []string{cwd, canonical} {
			files, _ := filepath.Glob(filepath.Join(root, "projects", claude.EncodedProject(dir), "*.jsonl"))
			paths = append(paths, files...)
		}
	} else {
		root := os.Getenv("CODEX_HOME")
		if root == "" {
			root = filepath.Join(home, ".codex")
		}
		now := time.Now()
		paths, _ = filepath.Glob(filepath.Join(root, "sessions", now.Format("2006"), now.Format("01"), now.Format("02"), "rollout-*.jsonl"))
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || time.Since(info.ModTime()) > 3*time.Minute {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), marker) {
			continue
		}
		id, matches := "", provider == "claude"
		for line := range strings.SplitSeq(string(data), "\n") {
			var row struct {
				Type, SessionID string
				Payload         struct {
					ID, CWD, Role string
					Content       json.RawMessage
				}
				Message struct{ Content json.RawMessage }
			}
			if json.Unmarshal([]byte(line), &row) != nil {
				continue
			}
			if provider == "claude" && row.Type == "assistant" && strings.Contains(string(row.Message.Content), marker) {
				return row.SessionID
			}
			if row.Type == "session_meta" {
				id, matches = row.Payload.ID, row.Payload.CWD == cwd || row.Payload.CWD == canonical
			}
			if matches && row.Payload.Role == "assistant" && strings.Contains(string(row.Payload.Content), marker) {
				return id
			}
		}
	}
	return ""
}
