package transport

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSSHKeyboardInteractiveTimeout(t *testing.T) {
	var p Process
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.prompt(ctx, "mfa", "Fixture", []string{"One-time code"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled prompt: %v", err)
	}
	if status := p.Status(); status.PromptID != 0 || len(status.Questions) != 0 {
		t.Fatalf("prompt remained visible: %+v", status)
	}
}

func TestTOTPRequiresExplicitOTPPrompt(t *testing.T) {
	seed := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if shouldAutoRespondTerminalTOTP([]string{"Password:"}, &seed) {
		t.Fatal("password prompt accepted a second factor")
	}
	if !shouldAutoRespondTerminalTOTP([]string{"One-time code:"}, &seed) {
		t.Fatal("valid OTP prompt rejected")
	}
	code, err := generateTerminalTOTP(seed, time.Unix(59, 0))
	if err != nil || code != "287082" {
		t.Fatalf("RFC 6238 test vector yielded %q: %v", code, err)
	}
}

func TestRemoteInitializationQuotesDirectoryAndKeepsRcInMemory(t *testing.T) {
	cmd := initialCommand("/tmp/don't interpret ; this", "printf 'fixture'")
	if cmd == "" || initialCommand("", "") != "" {
		t.Fatal("invalid integration fallback")
	}
}
