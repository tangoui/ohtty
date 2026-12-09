//go:build darwin || linux

package app

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
)

func TestChainKeepsOriginalArgvEnvironmentAndStatus(t *testing.T) {
	if os.Getenv("OHTTY_CHAIN_TEST") == "child" {
		marker := os.Args[len(os.Args)-1]
		if marker == "chain" {
			os.Exit(notifyChain([]string{"/bin/sh", "-c", `printf '%s|%s|%s' "$1" "$2" "$OHTTY_TEST_ORIGINAL"; printf 'original stderr' >&2; exit 7`, "original", "a b", "{ event }"}, model.TerminalHost{}))
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(exe, "-test.run", "^TestChainKeepsOriginalArgvEnvironmentAndStatus$", "--", "chain")
	env := []string{"OHTTY_CHAIN_TEST=child", "OHTTY_TEST_ORIGINAL=preserved", "OHTTY_IPC_ENDPOINT=" + filepath.Join(t.TempDir(), "unavailable")}
	c.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	b, err := c.Output()
	if ex, ok := err.(*exec.ExitError); !ok || ex.ExitCode() != 7 {
		t.Fatalf("exit: %v", err)
	}
	if got := string(b); got != "a b|{ event }|preserved" {
		t.Fatalf("stdout %q", got)
	}
	if got := strings.TrimSpace(stderr.String()); got != "original stderr" {
		t.Fatalf("stderr %q", got)
	}
}
