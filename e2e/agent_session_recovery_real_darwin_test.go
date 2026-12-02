package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

// The model fixture supplies every response locally. The daemon, chat host,
// PTY host and selected provider binary run with a fresh whitelist environment.
func TestT34IsolatedAgentFork(t *testing.T) {
	if os.Getenv("OHTTY_T34_TEST") != "1" {
		t.Skip("isolated real CLI regression requires installed binaries")
	}
	server := httptest.NewServer(http.HandlerFunc(t34ModelFixture))
	t.Cleanup(server.Close)
	root, err := os.MkdirTemp("/tmp", "ohtty-t34-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	binary := filepath.Join(root, "ohtty")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, repositoryRoot)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	for _, provider := range []agent.ID{"claude", "codex", "opencode", "qwen-code"} {
		t.Run(string(provider), func(t *testing.T) {
			program, _ := agent.Lookup(provider)
			if _, err := exec.LookPath(program.Program); err != nil {
				t.Skip(err)
			}
			testNativeFork(t, root, binary, server.URL, provider)
		})
	}
}

func testNativeFork(t *testing.T, root, binary, server string, provider agent.ID) {
	t.Helper()
	remote, call, cwd := isolatedAgentFixture(t, root, binary, server, provider)
	testNativeForkSession(t, remote, call, cwd, provider)
}

func isolatedAgentFixture(t *testing.T, root, binary, server string, provider agent.ID) (*client.Client, func(ipc.Control) ipc.Result, string) {
	t.Helper()
	base := filepath.Join(root, string(provider))
	home, codexHome, cwd, data := filepath.Join(base, "home"), filepath.Join(base, "codex"), filepath.Join(base, "work"), filepath.Join(base, "data")
	for _, dir := range []string{home, codexHome, cwd, data, filepath.Join(home, ".qwen")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	localRoot, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	cwd = localRoot
	profile, err := ipc.NewProfile(data)
	if err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf("model_provider = \"fixture\"\nmodel = \"fixture-model\"\n[model_providers.fixture]\nname = \"Fixture\"\nbase_url = %q\nrequires_openai_auth = false\nwire_api = \"responses\"\nrequest_max_retries = 0\nstream_max_retries = 0\n[projects.%q]\ntrust_level = \"trusted\"\n", server+"/v1", cwd)
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".qwen", "settings.json"), []byte(`{"security":{"auth":{"selectedType":"openai"},"folderTrust":{"enabled":false}},"model":{"name":"fixture-model"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	opencode := fmt.Sprintf(`{"model":"fixture/fixture-model","provider":{"fixture":{"npm":"@ai-sdk/openai-compatible","name":"Fixture","options":{"baseURL":%q,"apiKey":"fixture"},"models":{"fixture-model":{"name":"Fixture model"}}}}}`, server+"/v1")
	service := exec.Command(binary, "daemon", "--data-dir", data)
	service.Dir = cwd
	service.Env = []string{
		"HOME=" + home, "CODEX_HOME=" + codexHome, "PATH=" + os.Getenv("PATH"), "TERM=xterm-256color",
		"XDG_DATA_HOME=" + filepath.Join(home, "data"), "CI=1",
		"ANTHROPIC_API_KEY=fixture", "ANTHROPIC_BASE_URL=" + server, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"OPENAI_API_KEY=fixture", "OPENAI_MODEL=fixture-model", "OPENAI_BASE_URL=" + server + "/v1",
		"OPENCODE_CONFIG_CONTENT=" + opencode,
	}
	if provider == "goose" {
		service.Env = append(service.Env, "GOOSE_PROVIDER=openai", "GOOSE_MODEL=gpt-4o",
			"OPENAI_HOST="+server, "GOOSE_TELEMETRY_ENABLED=false")
	}
	service.Stderr = os.Stderr
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() { _ = service.Wait(); close(stopped) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
	var remote *client.Client
	waitT34(t, "isolated daemon", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		remote, err = client.Dial(ctx, profile)
		return err == nil
	})
	t.Cleanup(remote.Close)
	call := func(request ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
		defer cancel()
		var result ipc.Result
		if err := remote.Call(ctx, request, &result); err != nil {
			t.Fatalf("%s: %v", request.Op, err)
		}
		return result
	}
	return remote, call, cwd
}

func testNativeForkSession(t *testing.T, remote *client.Client, call func(ipc.Control) ipc.Result, cwd string, provider agent.ID) {
	t.Helper()
	if provider == "codex" {
		preview := call(ipc.Control{Op: "codexHookPreview", Dir: cwd})
		if preview.CodexHookConsent == "" || len(preview.CodexHooks) < 3 || call(ipc.Control{Op: "list"}).State.Settings.CodexHookConsent != "" {
			t.Fatalf("preview must list declarations with the switch off: %+v", preview.CodexHooks)
		}
		// Authorize only this test fixture's generated declarations.
		call(ipc.Control{Op: "codexHookTrust", Dir: cwd, Name: preview.CodexHookConsent})
	}
	result := call(ipc.Control{Op: "chatCreate", Dir: cwd, Chat: ipc.ChatRequest{AgentID: provider, Trusted: true}})
	tab := result.State.Session(result.SessionID).Tab(result.TabID)
	if tab == nil || tab.ConversationID == "" {
		t.Fatalf("chat did not open: %+v", result)
	}
	request := ipc.ChatRequest{ConversationID: tab.ConversationID, Generation: 1, Text: "parent fixture", ClientID: "parent"}
	call(ipc.Control{Op: "chatSend", Chat: request})
	var parent model.Conversation
	waitT34(t, "parent turn", func() bool {
		history := call(ipc.Control{Op: "chatHistory", Chat: request})
		if history.Chat == nil || history.ChatHost == nil || history.ChatHost.Working {
			return false
		}
		parent = call(ipc.Control{Op: "list"}).State.Conversations[tab.ConversationID]
		for _, event := range history.Chat.Events {
			if event.Kind == "error" {
				t.Fatalf("fixture turn: %s", event.Text)
			}
			if event.Kind == "done" && parent.Key.NativeID != "" {
				return true
			}
		}
		return false
	})
	child := call(ipc.Control{Op: "terminalFork", SessionID: result.SessionID, TabID: result.TabID, Chat: request})
	forked := child.State.Session(result.SessionID).Tab(child.TabID)
	if forked == nil || !strings.HasSuffix(forked.Name, " · 分叉") || child.PaneID == "" {
		t.Fatalf("new tab was not opened: %+v", forked)
	}
	if provider == "qwen-code" {
		stream, err := remote.Attach(t.Context(), child.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
		defer cancel()
		var screen strings.Builder
		for {
			frame, err := stream.Next(ctx)
			if err != nil {
				t.Fatalf("Qwen terminal readiness: %v, %q", err, screen.String())
			}
			if frame.Kind == ipc.Output || frame.Kind == ipc.ReplayChunk {
				screen.Write(frame.Payload)
			}
			lines := screen.String()
			if strings.Contains(lines, "Type your message") || strings.Contains(lines, "for shortcuts") {
				break
			}
		}
		if _, err := stream.Write([]byte("child fixture")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
		if _, err := stream.Write([]byte("\r")); err != nil {
			t.Fatal(err)
		}
	}
	waitT34(t, "fork startup", func() bool {
		state := call(ipc.Control{Op: "list"}).State
		pane := state.Session(result.SessionID).Pane(child.PaneID)
		if pane == nil || pane.Status == model.Exited {
			t.Fatalf("fork terminal did not stay active: %+v", pane)
		}
		if state.Conversations[parent.ID].Key.NativeID != parent.Key.NativeID || pane.ForkedFrom != parent.Key.NativeID {
			t.Fatal("fork replaced the source or lost provenance")
		}
		return pane.AgentID != "" && pane.AgentID != parent.Key.NativeID
	})
	request.ClientID, request.Text = "after-fork", "parent still available"
	call(ipc.Control{Op: "chatSend", Chat: request})
	t.Logf("verified %s parent history, native fork launch, and continued parent", provider)
}

func waitT34(t *testing.T, label string, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if predicate() {
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("%s timed out", label)
}

func t34ModelFixture(w http.ResponseWriter, r *http.Request) {
	var req struct{ Model string }
	_ = json.NewDecoder(r.Body).Decode(&req)
	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(event string, fields map[string]any) {
		if event != "" {
			fields["type"] = event
			fmt.Fprintf(w, "event: %s\n", event)
		}
		data, _ := json.Marshal(fields)
		fmt.Fprintf(w, "data: %s\n\n", data)
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/messages"):
		emit("message_start", map[string]any{"message": map[string]any{"id": "msg_fixture", "type": "message", "role": "assistant", "content": []any{}, "model": req.Model, "usage": map[string]int{"input_tokens": 1, "output_tokens": 0}}})
		emit("content_block_start", map[string]any{"index": 0, "content_block": map[string]string{"type": "text", "text": ""}})
		emit("content_block_delta", map[string]any{"index": 0, "delta": map[string]string{"type": "text_delta", "text": "fixture-ok"}})
		emit("content_block_stop", map[string]any{"index": 0})
		emit("message_delta", map[string]any{"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": map[string]int{"output_tokens": 1}})
		emit("message_stop", map[string]any{})
	case strings.HasSuffix(r.URL.Path, "/responses"):
		response := map[string]any{"id": "resp_fixture", "object": "response", "model": req.Model, "status": "in_progress", "output": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}
		msg := map[string]any{"type": "message", "id": "msg_fixture", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": "fixture-ok", "annotations": []any{}}}}
		emit("response.created", map[string]any{"response": response})
		emit("response.output_item.added", map[string]any{"output_index": 0, "item": map[string]any{"type": "message", "id": "msg_fixture", "role": "assistant", "status": "in_progress", "content": []any{}}})
		emit("response.output_text.delta", map[string]any{"item_id": "msg_fixture", "output_index": 0, "content_index": 0, "delta": "fixture-ok"})
		emit("response.output_item.done", map[string]any{"output_index": 0, "item": msg})
		response["status"], response["output"] = "completed", []any{msg}
		emit("response.completed", map[string]any{"response": response})
	default:
		for _, delta := range []map[string]any{
			{"index": 0, "delta": map[string]string{"role": "assistant", "content": "fixture-ok"}, "finish_reason": nil},
			{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"},
		} {
			emit("", map[string]any{"id": "chatcmpl_fixture", "object": "chat.completion.chunk", "model": req.Model, "created": 123, "choices": []any{delta}})
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}
}
