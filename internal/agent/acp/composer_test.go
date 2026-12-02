package acp

import (
	"encoding/json"
	"testing"
)

func TestACPComposerSessionConfig(t *testing.T) {
	var cfg composerConfig
	if err := json.Unmarshal([]byte(`{"configOptions":[{"id":"models","category":"model","currentValue":"one","options":[{"value":"one","name":"One"}]},{"id":"quick","category":"speed","type":"boolean","currentValue":true},{"id":"mode","category":"mode","currentValue":"ask","options":[{"value":"ask","name":"Ask"}]}]}`), &cfg); err != nil {
		t.Fatal(err)
	}
	state := cfg.state("ACP")
	if state.Current.Model != "one" || state.Current.Permission != "ask" || state.Current.Speed != "fast" || len(state.Models) != 1 || len(state.Models[0].Speeds) != 2 {
		t.Fatalf("%+v", state)
	}
}
