package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCatalogMatchesOrca14283(t *testing.T) {
	want := strings.Fields("claude claude-agent-teams codebuddy openclaude codex devin ante trae muse dsh zcode autohand opencode opencode2 mimo-code pi omp prime-agent qoder qoder-cn antigravity aider goose amp kilo kiro crush aug cline codebuff freebuff command-code continue cursor droid kimi mistral-vibe qwen-code rovo hermes openclaw copilot grok jcode gemini")
	got := []string{}
	for _, item := range Catalog() {
		got = append(got, string(item.ID))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("catalog = %v", got)
	}
	teams, _ := Lookup("claude-agent-teams")
	if teams.Program != "claude" {
		t.Fatalf("Teams should use Claude: %+v", teams)
	}
}

func TestProbeGUIAndLoginPATH(t *testing.T) {
	// Windows file systems have no execute bit, so the Unix lookup cannot see a fixture there.
	if runtime.GOOS != "windows" {
		gui, login := t.TempDir(), t.TempDir()
		for _, dir := range []string{gui, login} {
			if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\n"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		host := Host{GOOS: "darwin", GUIPath: gui, LoginPath: login}
		inventory, err := Probe(context.Background(), host, "codex")
		if err != nil {
			t.Fatal(err)
		}
		if inventory.GUI.Path != filepath.Join(gui, "codex") || inventory.Login.Path != filepath.Join(login, "codex") || inventory.Status != "different" {
			t.Fatalf("PATH inventory = %+v", inventory)
		}
	}
	win := t.TempDir()
	if err := os.WriteFile(filepath.Join(win, "codex.EXE"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	found, err := Probe(context.Background(), Host{GOOS: "windows", GUIPath: win, PathExt: ".EXE"}, "codex")
	if err != nil || found.GUI.Path != filepath.Join(win, "codex.EXE") {
		t.Fatalf("PATHEXT result %+v %v", found, err)
	}
	// npm installs a shell script for Git Bash next to its Windows
	// launcher; Windows cannot start the extensionless script.
	npm := t.TempDir()
	for _, name := range []string{"codex", "codex.cmd"} {
		if err := os.WriteFile(filepath.Join(npm, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	found, err = Probe(context.Background(), Host{GOOS: "windows", GUIPath: npm, PathExt: ".EXE;.CMD"}, "codex")
	if err != nil || !strings.EqualFold(found.GUI.Path, filepath.Join(npm, "codex.cmd")) {
		t.Fatalf("npm launcher result %+v %v", found, err)
	}
}

func TestTerminalLaunchArgv(t *testing.T) {
	t.Setenv("CLAUDE_CODE_CHILD_SESSION", "fixture")
	t.Setenv("CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS", "0")
	path := filepath.Join(t.TempDir(), "CLI tools", "claude")
	got, err := TerminalLaunch(Instance{AgentID: "claude-agent-teams", Path: path}, LaunchOptions{Directory: t.TempDir(), Model: "sonnet", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Args, []string{path, "--model", "sonnet", "--effort", "high"}) || !slices.Contains(got.Env, "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1") {
		t.Fatalf("unexpected launch arguments or missing Agent Teams override: %v", got.Args)
	}
	if slices.Contains(got.Env, "CLAUDE_CODE_CHILD_SESSION=fixture") || slices.Contains(got.Env, "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=0") {
		t.Fatal("launch kept markers or overrides from the parent session")
	}
}
