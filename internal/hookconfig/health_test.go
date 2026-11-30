package hookconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHookHealthDetectsMissingOrRewrittenChain(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, ".codex", "config.toml")
	if err := os.Mkdir(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(home, "original")
	if err := os.WriteFile(configPath, append([]byte("notify = "), tomlArgv([]string{original, "turn-ended"})...), 0600); err != nil {
		t.Fatal(err)
	}
	config := Config{Home: home, Root: home, Executable: filepath.Join(home, "ohssh")}
	changes, err := config.Preview(false)
	if err != nil {
		t.Fatal(err)
	}
	if !HasNotifyChain(changes) {
		t.Fatal("preview did not identify the original chain")
	}
	if err := config.Apply(changes); err != nil {
		t.Fatal(err)
	}
	status, err := config.Health()
	if err != nil || !status.Chain || status.Target == "" || status.TargetExecutable || status.OriginalExecutable {
		t.Fatalf("%+v %v", status, err)
	}
	if err := os.WriteFile(configPath, []byte("notify = [\"another-tool\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	status, err = config.Health()
	if err != nil || !status.Rewritten {
		t.Fatalf("external rewrite missed: %+v %v", status, err)
	}
}

func TestHookJSONFormatsWithTrailingCommaAndStableOrder(t *testing.T) {
	in := []byte("{\n  \"hooks\": {\n    \"Stop\": [\n      {\"hooks\":[{\"type\":\"command\",\"command\":\"existing\"}]}\n    ]\n  }\n}\n")
	out, err := editJSON(in, []string{"Stop"}, "/app/ohssh notify claude", false, false)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !json.Valid(out) || strings.Contains(s, "\n    ,") || !strings.Contains(s, "      },\n      {") || strings.Index(s, "existing") > strings.Index(s, "notify claude") {
		t.Fatalf("%s", s)
	}
}
