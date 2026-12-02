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
