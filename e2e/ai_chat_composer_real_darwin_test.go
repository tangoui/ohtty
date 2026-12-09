package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/acp"
	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/agent/codex"
)

type composerModelRequest struct {
	Model, Speed string
	ServiceTier  string                  `json:"service_tier"`
	OutputConfig struct{ Effort string } `json:"output_config"`
	Reasoning    struct{ Effort string }
}

func TestE2EChatComposerReal(t *testing.T) {
	for _, provider := range []struct {
		id      agent.ID
		adapter agent.Adapter
	}{
		{"claude", claude.Adapter{}},
		{"codex", codex.Adapter{}},
		{"opencode", acp.Adapter{}},
	} {
		t.Run(string(provider.id), func(t *testing.T) {
			key := "OHTTY_COMPOSER_" + strings.ToUpper(string(provider.id))
			binary := os.Getenv(key)
			if !filepath.IsAbs(binary) {
				t.Skipf("set %s to the absolute test CLI path", key)
			}
			root, cwd := t.TempDir(), t.TempDir()
			codexHome := filepath.Join(root, "codex")
			if err := os.MkdirAll(codexHome, 0700); err != nil {
				t.Fatal(err)
			}
			modelRequests := make(chan composerModelRequest, 16)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || !(strings.HasSuffix(r.URL.Path, "/messages") || strings.HasSuffix(r.URL.Path, "/responses")) {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				var request composerModelRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				select {
				case modelRequests <- request:
				default:
				}
				emitComposerModelResponse(w, r.URL.Path, request.Model)
			}))
			t.Cleanup(server.Close)
			config := fmt.Sprintf("model_provider = \"fixture\"\n[model_providers.fixture]\nname = \"Fixture\"\nbase_url = %q\nrequires_openai_auth = false\nwire_api = \"responses\"\nrequest_max_retries = 0\nstream_max_retries = 0\n[projects.%q]\ntrust_level = \"trusted\"\n", server.URL+"/v1", cwd)
			if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0600); err != nil {
				t.Fatal(err)
			}
			if provider.id == "claude" {
				claudeHome := filepath.Join(root, "claude")
				if err := os.MkdirAll(claudeHome, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(claudeHome, "settings.json"), []byte(`{"model":"sonnet","effortLevel":"high"}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			env := []string{
				"HOME=" + root, "TMPDIR=" + root, "PATH=/opt/homebrew/bin:/usr/bin:/bin", "LANG=en_US.UTF-8",
				"CODEX_HOME=" + codexHome, "CLAUDE_CONFIG_DIR=" + filepath.Join(root, "claude"), "XDG_CONFIG_HOME=" + filepath.Join(root, "config"),
				"XDG_DATA_HOME=" + filepath.Join(root, "data"), "XDG_CACHE_HOME=" + filepath.Join(root, "cache"),
				"DISABLE_TELEMETRY=1", "DISABLE_NONESSENTIAL_TRAFFIC=1", "ANTHROPIC_API_KEY=t36-fixture", "ANTHROPIC_BASE_URL=" + server.URL,
				"HTTP_PROXY=http://127.0.0.1:9", "HTTPS_PROXY=http://127.0.0.1:9", "ALL_PROXY=http://127.0.0.1:9", "NO_PROXY=127.0.0.1,localhost",
			}
			ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
			defer cancel()
			run, err := provider.adapter.Open(ctx, agent.StartRequest{
				Instance: agent.Instance{AgentID: provider.id, Path: binary}, Directory: cwd, Env: env, Trusted: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = run.Release(ctx)
			})
			composer := run.(agent.ComposerRun)
			var capabilities agent.ComposerState
			for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); {
				capabilities = composer.ComposerState()
				if len(capabilities.Models) > 0 {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			if len(capabilities.Models) == 0 {
				t.Fatalf("model catalog missing: %+v", capabilities)
			}
			if provider.id == "opencode" {
				var selected string
				for _, model := range capabilities.Models {
					if model.ID != capabilities.Current.Model {
						selected = model.ID
						break
					}
				}
				if selected == "" {
					t.Fatalf("no alternate ACP model in selection of %d models", len(capabilities.Models))
				}
				if err := composer.PrepareComposer(ctx, agent.ComposerSelection{Model: selected}); err != nil {
					t.Fatal(err)
				}
				if actual := composer.ComposerState().Current.Model; actual != selected {
					t.Fatalf("ACP model = %s, want %s", actual, selected)
				}
				return
			}

			baseline, ok := capabilities.Model("")
			if !ok || len(baseline.Efforts) == 0 {
				t.Fatalf("CLI default model lacks effort information: %+v", baseline)
			}
			selections := []agent.ComposerSelection{{Effort: baseline.Efforts[0].ID}}
			for _, model := range capabilities.Models {
				if model.ModelID == baseline.ModelID || len(model.Efforts) == 0 {
					continue
				}
				effort := model.Efforts[0].ID
				if _, supported := agent.ComposerOptionByID(model.Efforts, "high"); supported {
					effort = "high"
				}
				selections = append(selections, agent.ComposerSelection{Model: model.ID, Effort: effort})
				break
			}
			for _, option := range baseline.Speeds {
				if option.ID != agent.StandardSpeed {
					selections[0].Speed = option.ID
					break
				}
			}
			if len(baseline.Speeds) != 0 {
				selections = append(selections, agent.ComposerSelection{Speed: agent.StandardSpeed})
			}
			selections = append(selections, agent.ComposerSelection{})
			if provider.id == "claude" {
				if !strings.HasPrefix(baseline.ModelID, "claude-sonnet-") {
					t.Fatalf("CLI default ignored the configured model: %+v", baseline)
				}
				selections = append([]agent.ComposerSelection{{}}, selections...)
			}
			var sessionID string
			for i, selected := range selections {
				if err := composer.PrepareComposer(ctx, selected); err != nil {
					t.Fatalf("prepare turn %d: %v", i, err)
				}
				if err := run.Send(ctx, agent.Prompt{ClientID: fmt.Sprintf("foo-%d", i), Text: "Reply fixture-ok. Do not use tools.", Composer: &selected}); err != nil {
					t.Fatalf("send turn %d: %v", i, err)
				}
				waitComposerModelTurn(t, ctx, run, &sessionID)
				select {
				case captured := <-modelRequests:
					model, _ := capabilities.Model(selected.Model)
					if captured.Model != model.ModelID {
						t.Fatalf("turn %d model %q != %q", i, captured.Model, model.ModelID)
					}
					effort := captured.OutputConfig.Effort
					if provider.id == "codex" {
						effort = captured.Reasoning.Effort
					}
					wantEffort := selected.Effort
					if selected.Model == "" && wantEffort == "" {
						wantEffort = capabilities.Default.Effort
					}
					if wantEffort != "" && wantEffort != effort {
						t.Fatalf("turn %d effort %q != %q", i, effort, wantEffort)
					}
					speed := captured.Speed
					if provider.id == "codex" {
						speed = captured.ServiceTier
					}
					if selected.Speed != "" && selected.Speed != agent.StandardSpeed && speed != selected.Speed {
						t.Fatalf("turn %d speed %q != %q", i, speed, selected.Speed)
					}
					if selected.Speed == agent.StandardSpeed && speed != "" && speed != "default" {
						t.Fatalf("turn %d speed %q is not standard", i, speed)
					}
					t.Logf("turn %d session %s model %s effort %s speed %s", i, sessionID, captured.Model, effort, speed)
				case <-ctx.Done():
					t.Fatal("model endpoint did not receive turn")
				}
			}
			if sessionID == "" {
				t.Fatal("CLI did not report session ID")
			}
		})
	}
}

func waitComposerModelTurn(t *testing.T, ctx context.Context, run agent.Run, sessionID *string) {
	t.Helper()
	for {
		select {
		case event, ok := <-run.Events():
			if !ok {
				t.Fatal("CLI stopped before completing the turn")
			}
			switch event.Kind {
			case "session":
				if *sessionID != "" && *sessionID != event.Text {
					t.Fatalf("session changed to %s", event.Text)
				}
				*sessionID = event.Text
			case "done":
				return
			case "error":
				t.Fatalf("model turn failed: %s", event.Text)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func emitComposerModelResponse(w http.ResponseWriter, path, model string) {
	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(event string, fields map[string]any) {
		fields["type"] = event
		data, _ := json.Marshal(fields)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	}
	if strings.HasSuffix(path, "/messages") {
		emit("message_start", map[string]any{"message": map[string]any{"id": "msg_fixture", "type": "message", "role": "assistant", "content": []any{}, "model": model, "usage": map[string]int{"input_tokens": 1, "output_tokens": 0}}})
		emit("content_block_start", map[string]any{"index": 0, "content_block": map[string]string{"type": "text", "text": ""}})
		emit("content_block_delta", map[string]any{"index": 0, "delta": map[string]string{"type": "text_delta", "text": "fixture-ok"}})
		emit("content_block_stop", map[string]any{"index": 0})
		emit("message_delta", map[string]any{"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": map[string]int{"output_tokens": 1}})
		emit("message_stop", map[string]any{})
		return
	}
	response := map[string]any{"id": "resp_fixture", "object": "response", "model": model, "status": "in_progress", "output": []any{},
		"usage": map[string]int{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}
	message := map[string]any{"type": "message", "id": "msg_fixture", "role": "assistant", "status": "completed",
		"content": []any{map[string]any{"type": "output_text", "text": "fixture-ok", "annotations": []any{}}}}
	emit("response.created", map[string]any{"response": response})
	emit("response.output_item.added", map[string]any{"output_index": 0, "item": map[string]any{"type": "message", "id": "msg_fixture", "role": "assistant", "status": "in_progress", "content": []any{}}})
	emit("response.output_text.delta", map[string]any{"item_id": "msg_fixture", "output_index": 0, "content_index": 0, "delta": "fixture-ok"})
	emit("response.output_item.done", map[string]any{"output_index": 0, "item": message})
	response["status"], response["output"] = "completed", []any{message}
	emit("response.completed", map[string]any{"response": response})
}
