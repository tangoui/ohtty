package agent

import (
	"slices"
	"testing"
)

func TestCatalogSessionCapabilities(t *testing.T) {
	for _, descriptor := range Catalog() {
		caps := SessionSupportFor(descriptor.ID)
		if caps.Resume == "" || caps.Fork == "" || caps.Attention == "" {
			t.Errorf("%s has incomplete capabilities: %+v", descriptor.ID, caps)
		}
	}
	if got := SessionSupportFor("aider"); got.Resume != Unsupported || got.Fork != Unsupported {
		t.Fatalf("aider file restore was exposed as native resume/fork: %+v", got)
	}
	if got := SessionSupportFor("grok"); got.Resume != Unverified || got.Fork != Unverified {
		t.Fatalf("unverified CLI was exposed as integrated: %+v", got)
	}
	if !SessionSupportFor("qwen-code").Chat || !SessionSupportFor("kimi").Chat || !SessionSupportFor("copilot").Chat {
		t.Fatal("ACP clients with verified handshakes must be reachable")
	}
}

func TestExactTerminalResumeArgs(t *testing.T) {
	id := "0184aae7-fae2-4a24-9b04-85afe3ab7052"
	for _, tc := range []struct {
		provider ID
		want     []string
	}{
		{"claude", []string{"--resume", id}},
		{"claude-agent-teams", []string{"--resume", id}},
		{"codex", []string{"resume", id}},
		{"qwen-code", []string{"--resume", id}},
		{"kimi", []string{"--session", id}},
		{"copilot", []string{"--resume=" + id}},
	} {
		if got := SessionResumeArgs(tc.provider, id); !slices.Equal(got, tc.want) {
			t.Errorf("%s resume = %v, want %v", tc.provider, got, tc.want)
		}
		if got := SessionResumeArgs(tc.provider, "--last"); len(got) > 0 {
			t.Errorf("%s accepted a flag as a session ID: %v", tc.provider, got)
		}
	}
}

func TestGooseTerminalSessionIdentity(t *testing.T) {
	const id = "20261202_17"
	if got := SessionResumeArgs("goose", id); !slices.Equal(got, []string{"--resume", "--session-id", id, "--history"}) {
		t.Fatalf("incorrect Goose resume arguments: %v", got)
	}
	if got := TerminalSessionID("goose", "goose session --resume --session-id="+id); got != id {
		t.Fatalf("incorrect explicit Goose ID: %q", got)
	}
	if ValidSessionID("goose", "../../sessions") || ValidSessionID("goose", "--resume") {
		t.Fatal("accepted an invalid Goose ID")
	}
}
