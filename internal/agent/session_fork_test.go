package agent

import (
	"slices"
	"testing"
)

func TestTerminalForkKeepsParentOutOfResumeFlags(t *testing.T) {
	id := "0184aae7-fae2-4a24-9b04-85afe3ab7052"
	for _, test := range []struct {
		provider ID
		want     []string
	}{
		{"claude", []string{"--resume", id, "--fork-session"}},
		{"codex", []string{"fork", id}},
		{"qwen-code", []string{"--resume", id, "--fork-session"}},
		{"kimi", nil},
	} {
		if args := SessionForkArgs(test.provider, id); !slices.Equal(args, test.want) {
			t.Errorf("%s: fork args %v, want %v", test.provider, args, test.want)
		}
	}
	if args := SessionForkArgs("codex", "--last"); len(args) != 0 {
		t.Fatalf("fork accepted a session picker flag: %v", args)
	}
}
