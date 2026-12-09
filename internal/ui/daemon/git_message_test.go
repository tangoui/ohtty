package daemon

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func TestGitMessagePrompt(t *testing.T) {
	files := []byte("one\x00space two\x00")
	for _, size := range []int{200 << 10, 200<<10 + 1} {
		source := append(bytes.Repeat([]byte("a"), size-2), []byte("界")[:2]...)
		if size == 200<<10 {
			source[size-2], source[size-1] = 'b', 'c'
		}
		prompt, truncated := gitCommitPrompt(files, source)
		if truncated != (size > 200<<10) || !utf8.Valid(prompt) ||
			!strings.Contains(string(prompt), "space two") || !strings.Contains(string(prompt), "one") {
			t.Fatalf("prompt bytes = %d, truncation %v", len(prompt), truncated)
		}
	}
	dir := gitFixture(t)
	fixtureFile(t, dir, "sample", "STAGED-ONLY")
	fixtureGit(t, dir, "add", "sample")
	fixtureFile(t, dir, "sample", "UNSTAGED-CONTENT")
	repo, err := openGit(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	prompt, truncated, err := readGitCommitPrompt(t.Context(), repo)
	if err != nil || truncated || !bytes.Contains(prompt, []byte("STAGED-ONLY")) || bytes.Contains(prompt, []byte("UNSTAGED-CONTENT")) {
		t.Fatalf("staged prompt = %q, %v", prompt, err)
	}
}

func TestGitMessageProviderRunsBeforeJudgingAuthentication(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell provider fixture")
	}
	dir, err := filepath.EvalSymlinks(gitFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	fixtureFile(t, dir, "sample", "STAGED-ONLY")
	fixtureGit(t, dir, "add", "sample")
	fixtureHome := t.TempDir()
	t.Setenv("HOME", fixtureHome)
	t.Setenv("CODEX_HOME", filepath.Join(fixtureHome, ".codex"))
	t.Setenv("T64_FIXTURE_PROVIDER_KEY", "fixture-key")
	t.Setenv("CODEX_THREAD_ID", "outer-thread")
	executable := filepath.Join(fixtureHome, "codex")
	probe := filepath.Join(fixtureHome, "login-probe")
	req := ipc.Control{SessionID: "session", TabID: "git", Inspect: ipc.InspectionRequest{Root: dir}}
	d := &Daemon{state: model.State{
		Sessions: []model.Session{{ID: req.SessionID, Tabs: []model.Tab{{ID: req.TabID, Kind: model.GitTab, Directory: dir}}}},
		Settings: model.Settings{
			GitCommitAI: model.GitCommitAISettings{Provider: "codex"},
			AgentPaths:  map[agent.ID]string{"codex": executable},
		},
	}}
	for _, test := range []struct {
		name, response, want string
	}{
		{"custom-provider", `printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"Fixture commit"}}'`, "complete"},
		{"http-401-stderr", `printf '%s\n' 'unexpected status 401' >&2; exit 1`, "sign-in"},
		{"login-error-event", `printf '%s\n' '{"type":"turn.failed","error":{"message":"Not logged in"}}'`, "sign-in"},
		{"ordinary-error", `printf '%s\n' 'provider request timed out' >&2; exit 1`, "failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("T64_LOGIN_PROBE", probe)
			script := `#!/bin/sh
if [ "$1" = login ]; then
    touch "$T64_LOGIN_PROBE"
    echo 'Not logged in'
    exit 1
fi
[ "$1" = exec ] && [ "$T64_FIXTURE_PROVIDER_KEY" = fixture-key ] && [ -z "$CODEX_THREAD_ID" ] || exit 2
grep -q STAGED-ONLY || exit 3
` + test.response + "\n"
			if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			var events []ipc.GitMessageEvent
			d.streamGitMessage(t.Context(), req, func(event ipc.GitMessageEvent) { events = append(events, event) })
			if len(events) == 0 || events[len(events)-1].Status != test.want {
				t.Fatalf("generation events = %#v, want %q", events, test.want)
			}
			if _, err := os.Stat(probe); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("provider received a login status call: %v", err)
			}
		})
	}
}
