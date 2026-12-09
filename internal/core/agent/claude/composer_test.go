package claude

import (
	"encoding/json"
	"testing"
)

func TestClaudeComposerControlRoundTrip(t *testing.T) {
	var init composerInit
	raw := []byte(`{"models":[{"value":"default","resolvedModel":"opus-one","displayName":"Default","supportsFastMode":true,"supportedEffortLevels":["high"]},{"value":"sonnet","resolvedModel":"sonnet-one","displayName":"Sonnet","supportedEffortLevels":["medium"]}],"account":{"apiProvider":"firstParty"},"current_permission_mode":"default","fast_mode_state":"off","fast_mode_disabled_reason":"sdk_opt_in_required"}`)
	if err := json.Unmarshal(raw, &init); err != nil {
		t.Fatal(err)
	}
	state := init.state()
	if model, _ := state.Model(""); model.ModelID != "opus-one" || len(model.Speeds) != 2 || len(model.Efforts) != 1 {
		t.Fatalf("default model: %+v", model)
	}
	if model, _ := state.Model("sonnet"); model.Provider != "Anthropic" || len(model.Speeds) != 0 {
		t.Fatalf("sonnet: %+v", model)
	}
}

func TestClaudeComposerModelNamesMatchIDs(t *testing.T) {
	var init composerInit
	raw := []byte(`{"models":[
		{"value":"default","resolvedModel":"claude-opus-5-5","displayName":"Default (recommended)"},
		{"value":"opus","resolvedModel":"claude-opus-5-5","displayName":"Opus 5.5"},
		{"value":"fable","resolvedModel":"claude-fable-5","displayName":"claude-opus-5-5"},
		{"value":"sonnet","resolvedModel":"claude-sonnet-5","displayName":"claude-opus-5-5"},
		{"value":"haiku","resolvedModel":"claude-haiku-5-5"}
	]}`)
	if err := json.Unmarshal(raw, &init); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"effective":{"effortLevel":"high"},"applied":{"model":"claude-sonnet-5","effort":"medium"}}`), &init.settings); err != nil {
		t.Fatal(err)
	}

	state := init.state()
	if model, _ := state.Model(""); model.ModelID != "claude-sonnet-5" || model.Label != "Sonnet 5" || state.Default.Effort != "medium" {
		t.Fatalf("CLI default = %+v with effort %q", model, state.Default.Effort)
	}
	names := map[string]bool{}
	for _, want := range []struct{ id, model, label string }{
		{"opus", "claude-opus-5-5", "Opus 5.5"},
		{"fable", "claude-fable-5", "Fable 5"},
		{"sonnet", "claude-sonnet-5", "Sonnet 5"},
		{"haiku", "claude-haiku-5-5", "Haiku 5.5"},
	} {
		model, ok := state.Model(want.id)
		if !ok || model.ModelID != want.model || model.Label != want.label || names[model.Label] {
			t.Errorf("model %q = %+v, want %q / %q with unique label", want.id, model, want.model, want.label)
		}
		names[model.Label] = true
	}
}
