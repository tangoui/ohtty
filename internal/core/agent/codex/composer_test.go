package codex

import (
	"encoding/json"
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
)

func TestCodexComposerKeepsConfiguredSandbox(t *testing.T) {
	baseline := json.RawMessage(`{"type":"workspaceWrite","networkAccess":true,"writableRoots":["/other"],"excludeTmpdirEnvVar":true}`)
	r := run{}
	r.setComposerBaseline(threadResult{ApprovalPolicy: json.RawMessage(`"on-request"`), Sandbox: baseline})
	r.setComposerPermissions([]string{"on-request"}, []string{"workspace-write"})
	state := r.ComposerState()
	if len(state.Permissions) != 1 || state.Current.Permission != "workspace-write" {
		t.Fatalf("unexpected permissions: %+v", state)
	}
	params := map[string]any{}
	if err := r.composerTurnParams(params, agent.ComposerSelection{Permission: "workspace-write"}); err != nil {
		t.Fatal(err)
	}
	if got := params["sandboxPolicy"].(json.RawMessage); string(got) != string(baseline) {
		t.Fatalf("sandbox config lost: %s", got)
	}
}

func TestCodexComposerModelListAndTurn(t *testing.T) {
	var listed modelListPage
	if err := json.Unmarshal([]byte(`{"nextCursor":"next","data":[{"id":"one","model":"open-one","displayName":"One","isDefault":true,"supportedReasoningEfforts":[{"reasoningEffort":"low"}],"serviceTiers":[{"id":"priority","name":"Fast"}],"inputModalities":["image"]},{"id":"two","model":"open-two","displayName":"One","supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}`), &listed); err != nil {
		t.Fatal(err)
	}
	base := threadResult{Model: "open-one", ModelProvider: "test", ReasoningEffort: "low", ApprovalPolicy: json.RawMessage(`"on-request"`), Sandbox: json.RawMessage(`{"type":"readOnly","networkAccess":false}`)}
	r := run{}
	r.setComposerBaseline(base)
	r.setComposerModels(listed.Data, true)
	if len(r.ComposerState().Models) != 2 || listed.NextCursor != "next" {
		t.Fatal("model catalog or pagination missing")
	}
	for id, want := range map[string]string{"open-one": "Open One", "open-two": "Open Two"} {
		model, _ := r.ComposerState().Model(id)
		if model.ModelID != id || model.Label != want {
			t.Errorf("model %q = %+v, want label %q", id, model, want)
		}
	}
	first := map[string]any{}
	request := agent.ComposerSelection{Effort: "low", Speed: "priority"}
	if err := r.composerTurnParams(first, request); err != nil || first["serviceTierForTurn"] != "priority" {
		t.Fatalf("fast request: %v %v", first, err)
	}
	r.markComposerApplied(request)
	second := map[string]any{}
	if err := r.composerTurnParams(second, agent.ComposerSelection{Model: "open-two", Effort: "high"}); err != nil || second["model"] != "open-two" || second["effort"] != "high" {
		t.Fatalf("model switch: %v %v", second, err)
	}
	r.markComposerApplied(agent.ComposerSelection{Model: "open-two", Effort: "high"})
	reset := map[string]any{}
	if err := r.composerTurnParams(reset, agent.ComposerSelection{}); err != nil || reset["model"] != "open-one" || reset["effort"] != "low" {
		t.Fatalf("default restore: %v %v", reset, err)
	}
}
