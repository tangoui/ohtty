package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGitMessageProvider(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell provider fixtures")
	}
	t.Setenv("CLAUDECODE", "nested")
	for _, provider := range []struct {
		id           ID
		auth, events string
	}{
		{"claude", `{"loggedIn":true}`, `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Improve "}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"tool"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"the diff"}}}`},
		{"codex", "Logged in using ChatGPT", `{"type":"item.completed","item":{"type":"agent_message","text":"Improve "}}
{"type":"item.completed","item":{"type":"command_execution","text":"tool"}}
{"type":"item.completed","item":{"type":"agent_message","text":"the diff"}}`},
	} {
		t.Run(string(provider.id), func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), string(provider.id))
			script := "#!/bin/sh\n[ -z \"$CLAUDECODE\" ] || exit 4\ncase \"$1\" in auth|login) printf '%s\\n' '" + provider.auth +
				"';; *) [ -z \"$(ls -A)\" ] || exit 3; grep -q STAGED || exit 2; printf '%s\\n' '" + provider.events + "' ;; esac\n"
			if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if err := GitMessageAuth(t.Context(), provider.id, exe); err != nil {
				t.Fatal(err)
			}
			var fragments []string
			err := StreamGitMessage(t.Context(), provider.id, exe, strings.NewReader("STAGED"), func(s string) { fragments = append(fragments, s) })
			if err != nil || len(fragments) != 2 || strings.Join(fragments, "") != "Improve the diff" {
				t.Fatalf("fragments = %q, %v", fragments, err)
			}
		})
	}
}
