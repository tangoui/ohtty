package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/aicontrol"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestAIControlReadOnly(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	root, err := os.MkdirTemp("/private/tmp", "t53-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("TMPDIR", root)
	t.Setenv("CODEX_HOME", filepath.Join(os.Getenv("HOME"), ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(os.Getenv("HOME"), ".claude"))
	if err := os.Mkdir(os.Getenv("HOME"), 0700); err != nil {
		t.Fatal(err)
	}
	profile, err := ipc.NewProfile(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "ohtty")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "tango_dev", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build ohtty: %v\n%s", err, out)
	}
	start := func(executable string) (*client.Client, <-chan struct{}) {
		t.Helper()
		cmd := exec.Command(executable, "exec-clean", executable, "daemon", "--data-dir", profile.Root)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stopped := reapFixtureDaemon(t, cmd, profile)
		ctx, cancel := context.WithTimeout(t.Context(), 28*time.Second)
		defer cancel()
		for ctx.Err() == nil {
			if remote, err := client.Dial(ctx, profile); err == nil {
				t.Cleanup(remote.Close)
				return remote, stopped
			}
			select {
			case <-stopped:
				t.Fatal("daemon exited")
			case <-time.After(40 * time.Millisecond):
			}
		}
		t.Fatal("daemon did not accept connections")
		return nil, nil
	}
	old := os.Getenv("OHTTY_AI_UPGRADE_FROM")
	if old == "" {
		old = binary
	}
	remote, stopped := start(old)
	call := func(c *client.Client, request ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 28*time.Second)
		defer cancel()
		var result ipc.Result
		if err := c.Call(ctx, request, &result); err != nil {
			t.Fatalf("%s: %v", request.Op, err)
		}
		return result
	}
	created := call(remote, ipc.Control{Op: "create", Dir: root, Name: "T53 shell", Command: model.Command{Kind: model.Shell}})
	attach := func(c *client.Client) *client.Stream {
		t.Helper()
		s, err := c.Attach(t.Context(), created.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	stream := attach(remote)
	write := func(s *client.Stream, command string) {
		t.Helper()
		if _, err := s.Write([]byte(command + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	write(stream, "printf 'before_%s\\n' upgrade")
	requirePTYText(t, stream, "before_upgrade")
	hostState := func() ipc.HostState {
		t.Helper()
		path := filepath.Join(profile.Root, ipc.HostProfile(profile, created.PaneID).Socket+".state")
		data, err := os.ReadFile(path)
		var result ipc.HostState
		if err != nil || json.Unmarshal(data, &result) != nil || result.HostPID <= 1 || result.PID <= 1 {
			t.Fatalf("cannot read host state %s: %v", path, err)
		}
		return result
	}
	before := hostState()
	for _, pid := range []int{before.HostPID, before.PID} {
		if original, ok := ipc.LookupProcess(pid); ok {
			t.Cleanup(func() {
				if current, ok := ipc.LookupProcess(pid); ok && current.Birth == original.Birth {
					_ = syscall.Kill(pid, syscall.SIGTERM)
				}
			})
		}
	}
	call(remote, ipc.Control{Op: "shutdown"})
	<-stopped
	target := os.Getenv("OHTTY_AI_PACKAGED_WINDOW")
	if target == "" {
		target = binary
	}
	helper := os.Getenv("OHTTY_AI_PACKAGED_DAEMON")
	if helper == "" {
		helper = target
	}
	remote, stopped = start(helper)
	if after := hostState(); before.HostPID != after.HostPID || before.PID != after.PID || before.Instance != after.Instance {
		t.Fatalf("upgrade replaced PTY: before %v, after %v", before, after)
	}
	t.Logf("hot upgrade kept host PID %d and shell PID %d", before.HostPID, before.PID)

	connection, err := aicontrol.Dial(t.Context(), profile, ipc.AIHint{Session: created.SessionID, Pane: created.PaneID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(connection.Close)
	ai := func(request ipc.AICall) ipc.AIResult {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 28*time.Second)
		defer cancel()
		result, err := connection.Call(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if off := ai(ipc.AICall{Method: "tool", Tool: "list_sessions"}); off.Code != "disabled" {
		t.Fatalf("default switch was not off: %+v", off)
	}
	if target != binary {
		// Release launchers do not expose Tango's development automation channel.
		connection.Close()
		call(remote, ipc.Control{Op: "shutdown"})
		<-stopped
		db, err := store.Open(filepath.Join(profile.Root, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		state, err := db.LoadForRecovery()
		if err != nil {
			t.Fatal(err)
		}
		state.Settings.AIControl = true
		if err := db.Save(state); err != nil {
			t.Fatal(err)
		}
		remote, _ = start(helper)
		connection, err = aicontrol.Dial(t.Context(), profile, ipc.AIHint{Session: created.SessionID, Pane: created.PaneID})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(connection.Close)
	} else {
		call(remote, ipc.Control{Op: "setLanguage", Settings: model.Settings{Language: i18n.Chinese}})
		for _, mode := range []string{"light", "dark"} {
			app := automation.Launch(t, binary, "window", "--data-dir", profile.Root, "--appearance", mode, "--session", created.SessionID)
			win := ohttyWindow(app)
			win.Find(a11y.RoleButton, "设置菜单").Click()
			win.Find(a11y.RoleMenuItem, "设置…").Click()
			win.Find(a11y.RoleButton, "设置 AI 控制").Click()
			toggle := win.Find(a11y.RoleSwitch, "允许 AI 通过 MCP 查看和操作 ohtty")
			if mode == "light" {
				toggle.Click()
			}
			toggle.WaitState(a11y.Checked)
			if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
				win.SaveScreenshot(filepath.Join(evidence, "ai-control-"+mode+".png"))
			}
			app.Quit()
		}
	}
	report := ai(ipc.AICall{Method: "status"})
	var identity ipc.AIConnection
	if err := json.Unmarshal(report.Data, &identity); err != nil || !identity.External {
		t.Fatalf("forged hint was accepted: %+v", report)
	}
	if result := ai(ipc.AICall{Method: "tool", Tool: "list_sessions"}); result.Code != "" || !strings.Contains(string(result.Data), created.PaneID) {
		t.Fatalf("list_sessions: %+v", result)
	}
	if fail := ai(ipc.AICall{Method: "tool", Tool: "split_pane"}); fail.Code != "read_only" {
		t.Fatalf("external split: %+v", fail)
	}
	if fail := ai(ipc.AICall{Method: "tool", Tool: "read_terminal", Args: json.RawMessage(`{"lines":2001}`)}); fail.Code != "invalid_arguments" {
		t.Fatalf("strict pane and limit: %+v", fail)
	}
	terminalURI := "ohtty://pane/" + created.PaneID + "/output"
	if result := ai(ipc.AICall{Method: "subscribe", URI: terminalURI}); result.Code != "" {
		t.Fatalf("subscribe: %+v", result)
	}
	stream = attach(remote)
	write(stream, "printf '\\033[31mready_%s\\033[0m\\n' after_upgrade")
	requirePTYText(t, stream, "ready_after_upgrade")
	result := ai(ipc.AICall{Method: "read", URI: terminalURI})
	if result.Code != "" || !strings.Contains(string(result.Data), "ready_after_upgrade") || strings.Contains(string(result.Data), "\\u001b") {
		t.Fatalf("plain terminal resource: %+v", result)
	}
	select {
	case notification := <-connection.Updates():
		if notification.URI != terminalURI {
			t.Fatalf("wrong subscription notification: %+v", notification)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal output subscription did not update")
	}
	waitArgs, _ := json.Marshal(map[string]any{"pane": created.PaneID, "until": "text", "text": "ready_after_upgrade", "timeout_ms": 1500})
	if result := ai(ipc.AICall{Method: "tool", Tool: "wait_for", Args: waitArgs}); result.Code != "" {
		t.Fatalf("wait_for: %+v", result)
	}
	write(stream, fmt.Sprintf("if %s ctl read_terminal >/dev/null; then printf 'verified_%%s\\n' ancestry; fi", strconv.Quote(target)))
	waitArgs, _ = json.Marshal(map[string]any{"pane": created.PaneID, "until": "text", "text": "verified_ancestry", "timeout_ms": 20000})
	if result := ai(ipc.AICall{Method: "tool", Tool: "wait_for", Args: waitArgs}); result.Code != "" {
		query, _ := json.Marshal(map[string]any{"pane": created.PaneID, "lines": 20})
		output := ai(ipc.AICall{Method: "tool", Tool: "read_terminal", Args: query})
		t.Fatalf("inherited target was unavailable to a real PTY child: %+v\n%s", result, output.Data)
	}
	t.Log("verified a real post-upgrade PTY child through the inherited ctl target")
	ctl := exec.CommandContext(t.Context(), target, "ctl", "--json", "list_sessions", "--data-dir", profile.Root)
	if output, err := ctl.CombinedOutput(); err != nil || !json.Valid(output) || !strings.Contains(string(output), created.SessionID) {
		t.Fatalf("ctl list_sessions: %v\n%s", err, output)
	}
	verifyAIStdio(t, target, profile.Root, created.PaneID)
	if target == binary {
		verifyAIWrites(t, binary, root, profile, remote, stream, created.SessionID, ai)
	}
	switch os.Getenv("OHTTY_AI_REAL_CLIENTS") {
	case "all":
		verifyClaudeMCP(t, target, root, stream, ai, created.PaneID)
		verifyCodexMCP(t, target, root, stream, ai, created.PaneID)
	case "claude":
		verifyClaudeMCP(t, target, root, stream, ai, created.PaneID)
	case "codex":
		verifyCodexMCP(t, target, root, stream, ai, created.PaneID)
	}
}

func verifyAIWrites(t *testing.T, binary, root string, profile ipc.Profile, remote *client.Client, stream *client.Stream, source string, external func(ipc.AICall) ipc.AIResult) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	call := func(r ipc.Control) ipc.Result {
		t.Helper()
		var result ipc.Result
		if err := remote.Call(ctx, r, &result); err != nil {
			t.Fatalf("%s: %v", r.Op, err)
		}
		return result
	}
	status := external(ipc.AICall{Method: "status"})
	var identity ipc.AIConnection
	if err := json.Unmarshal(status.Data, &identity); err != nil || identity.ID == "" {
		t.Fatalf("external identity: %+v", status)
	}
	if result := external(ipc.AICall{Method: "tool", Tool: "create_session"}); result.Code != "read_only" {
		t.Fatalf("external write before grant: %+v", result)
	}
	call(ipc.Control{Op: "aiAdmin", AIAdmin: &ipc.AIAdmin{Client: identity.ID, Grant: new(true)}})
	args, _ := json.Marshal(map[string]string{"directory": root, "name": "T53 target"})
	created := external(ipc.AICall{Method: "tool", Tool: "create_session", Args: args})
	var target struct{ Session, Tab, Pane string }
	if err := json.Unmarshal(created.Data, &target); err != nil || target.Session == "" {
		t.Fatalf("external create after grant: %+v", created)
	}
	call(ipc.Control{Op: "aiAdmin", AIAdmin: &ipc.AIAdmin{Client: identity.ID, Grant: new(false)}})
	if result := external(ipc.AICall{Method: "tool", Tool: "create_session", Args: args}); result.Code != "read_only" {
		t.Fatalf("external write after revocation: %+v", result)
	}

	command := func(args, file string) string {
		t.Helper()
		path := filepath.Join(root, file)
		script := strconv.Quote(binary) + " ctl --json " + args + " > " + strconv.Quote(path) + ".tmp"
		script += "; mv " + strconv.Quote(path) + ".tmp " + strconv.Quote(path)
		if _, err := stream.Write([]byte(script + "\n")); err != nil {
			t.Fatal(err)
		}
		return path
	}
	waitFile := func(path string) []byte {
		t.Helper()
		for ctx.Err() == nil {
			if data, err := os.ReadFile(path); err == nil {
				return data
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("ctl output not created: %s", filepath.Base(path))
		return nil
	}
	open := waitFile(command("split_pane --direction down", "opened"))
	var newPane struct{ Pane string }
	if err := json.Unmarshal(open, &newPane); err != nil || newPane.Pane == "" {
		t.Fatalf("same-session split: %s", open)
	}
	syncArgs, _ := json.Marshal(map[string]any{"pane": newPane.Pane, "until": "idle", "timeout_ms": 10000})
	if reply := external(ipc.AICall{Method: "tool", Tool: "wait_for", Args: syncArgs}); reply.Code != "" {
		t.Fatalf("new shell did not report a clean prompt: %+v", reply)
	}
	run := waitFile(command("run_command --pane "+newPane.Pane+" --command 'echo fixture_output; (exit 7)'", "ran"))
	var execution struct {
		Text      string
		CommandID uint64 `json:"command_id"`
		ExitCode  int    `json:"exit_code"`
	}
	if err := json.Unmarshal(run, &execution); err != nil || execution.CommandID == 0 || execution.ExitCode != 7 ||
		execution.Text != "fixture_output" {
		t.Fatalf("run_command: %s", run)
	}

	app := automation.Launch(t, binary, "window", "--data-dir", profile.Root, "--session", source)
	defer func() {
		if app != nil {
			app.Quit()
		}
	}()
	win := ohttyWindow(app)
	for index, test := range []struct {
		button, name string
	}{
		{"拒绝", "denied"},
		{"允许一次", "allowed"},
		{"本会话总是允许", "remembered"},
	} {
		out := command("rename --session "+target.Session+" --name "+test.name, test.name)
		button := win.Find(a11y.RoleButton, test.button)
		button.WaitState(a11y.Focusable)
		if index == 0 {
			if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
				win.SaveScreenshot(filepath.Join(evidence, "ai-control-approval.png"))
			}
		}
		button.Click()
		reply := waitFile(out)
		if (index == 0 && !strings.Contains(string(reply), "denied")) ||
			(index > 0 && !strings.Contains(string(reply), target.Session)) {
			t.Fatalf("%s: %s", test.name, reply)
		}
	}
	snapshot := call(ipc.Control{Op: "aiWorkspace", Active: true}).AIWorkspace
	if snapshot == nil || len(snapshot.Grants) != 1 || len(snapshot.Audit) == 0 {
		t.Fatalf("grant and audit: %+v", snapshot)
	}
	call(ipc.Control{Op: "aiAdmin", AIAdmin: &ipc.AIAdmin{Revoke: snapshot.Grants[0].ID}})
	renamed := command("rename --session "+target.Session+" --name revoked", "revoked")
	win.Find(a11y.RoleButton, "拒绝").Click()
	if reply := waitFile(renamed); !strings.Contains(string(reply), "denied") {
		t.Fatalf("renamed across sessions after grant was revoked: %s", reply)
	}
	out := command("close --session "+target.Session, "closed")
	win.Find(a11y.RoleButton, "允许一次").Click()
	if reply := waitFile(out); !strings.Contains(string(reply), target.Session) {
		t.Fatalf("close: %s", reply)
	}

	app.Quit()
	app = nil
	dark := automation.Launch(t, binary, "window", "--data-dir", profile.Root, "--session", source, "--appearance", "dark")
	defer dark.Quit()
	win = ohttyWindow(dark)
	host, fixtureInput := productionAIFixture(t)
	call(ipc.Control{Op: "saveSSHHost", SSHHost: host})
	sshPane := call(ipc.Control{Op: "createSSHTab", SessionID: source, Name: host.ID})
	for _, auth := range []struct{ stage, answer string }{{"trust", "yes"}, {"auth", "fixture-password"}} {
		state := waitProductionAIStage(t, call, sshPane, auth.stage)
		call(ipc.Control{Op: "sshAnswer", SessionID: source, PaneID: sshPane.PaneID, Sequence: state.PromptID, SSHAnswers: []string{auth.answer}})
	}
	waitProductionAIStage(t, call, sshPane, "ready")
	waitSSH, _ := json.Marshal(map[string]any{"pane": sshPane.PaneID, "until": "idle", "timeout_ms": 10000})
	if reply := external(ipc.AICall{Method: "tool", Tool: "wait_for", Args: waitSSH}); reply.Code != "" {
		t.Fatalf("fixture SSH prompt: %+v", reply)
	}
	for _, fixture := range []struct {
		label, args, input string
	}{
		{"ssh-run-one", "run_command --command 'fixture_one'", "fixture_one"},
		{"ssh-run-two", "run_command --command 'fixture_two'", "fixture_two"},
		{"ssh-keys", "send_keys --keys '[\"Ctrl+C\"]'", "Ctrl+C"},
	} {
		result := command(fixture.args+" --pane "+sshPane.PaneID, fixture.label)
		button := win.Find(a11y.RoleButton, "允许一次")
		button.WaitState(a11y.Focusable)
		select {
		case input := <-fixtureInput:
			t.Fatalf("production SSH received input before approval: %q", input)
		default:
		}
		if fixture.label == "ssh-run-one" {
			if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
				win.SaveScreenshot(filepath.Join(evidence, "ai-control-production-approval.png"))
			}
		}
		button.Click()
		select {
		case input := <-fixtureInput:
			if input != fixture.input {
				t.Fatalf("production SSH received %q, want %q", input, fixture.input)
			}
		case <-ctx.Done():
			t.Fatal("production SSH did not receive approved input")
		}
		reply := waitFile(result)
		var decoded map[string]any
		if json.Unmarshal(reply, &decoded) != nil || decoded["code"] != nil {
			t.Fatalf("%s: %s", fixture.label, reply)
		}
	}
}

func verifyClaudeMCP(t *testing.T, binary, root string, stream *client.Stream, ai func(ipc.AICall) ipc.AIResult, pane string) {
	t.Helper()
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(root, "claude-mcp")
	script := fmt.Sprintf("#!/bin/sh\nif %s ctl read_terminal >/dev/null; then printf verified > %s; fi\nexec %s mcp\n",
		strconv.Quote(binary), strconv.Quote(filepath.Join(root, "claude-source")), strconv.Quote(binary))
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	config := map[string]any{"mcpServers": map[string]any{"ohtty": map[string]any{"type": "stdio", "command": wrapper}}}
	data, _ := json.Marshal(config)
	for _, dir := range []string{os.Getenv("HOME"), os.Getenv("CLAUDE_CONFIG_DIR")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".claude.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := stream.Write([]byte(strconv.Quote(claude) + " mcp list && printf 'Claude_ohtty_%s\\n' connected\n")); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"pane": pane, "until": "text", "text": "Claude_ohtty_connected", "timeout_ms": 20000})
	if result := ai(ipc.AICall{Method: "tool", Tool: "wait_for", Args: args}); result.Code != "" {
		query, _ := json.Marshal(map[string]any{"pane": pane, "lines": 30})
		output := ai(ipc.AICall{Method: "tool", Tool: "read_terminal", Args: query})
		t.Fatalf("Claude Code MCP health check: %+v\n%s", result, output.Data)
	}
	if at, err := os.ReadFile(filepath.Join(root, "claude-source")); err != nil || string(at) != "verified" {
		t.Fatalf("Claude Code started MCP outside the PTY ancestry: %v", err)
	}
	t.Log("Claude Code connected to ohtty MCP from the verified PTY")
}

func verifyCodexMCP(t *testing.T, binary, root string, stream *client.Stream, ai func(ipc.AICall) ipc.AIResult, pane string) {
	t.Helper()
	codex, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(root, "codex-mcp")
	marker := filepath.Join(root, "codex-source")
	dataDir := strconv.Quote(filepath.Join(root, "data"))
	script := fmt.Sprintf("#!/bin/sh\nif %s ctl read_terminal --data-dir %s >/dev/null; then printf verified > %s; fi\nexec %s mcp --data-dir %s\n",
		strconv.Quote(binary), dataDir, strconv.Quote(marker), strconv.Quote(binary), dataDir)
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	codexHome := os.Getenv("CODEX_HOME")
	if err := os.MkdirAll(codexHome, 0700); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf("[mcp_servers.ohtty]\ncommand = %s\n", strconv.Quote(wrapper))
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(root, "codex_probe.py")
	const program = `import json
import subprocess
import sys

def probe(reader, writer):
    def send(message):
        writer.write(json.dumps(message) + "\n")
        writer.flush()

    def receive(request_id):
        for line in reader:
            reply = json.loads(line)
            if reply.get("id") == request_id:
                return reply
        raise RuntimeError("Codex app-server disconnected")

    send({"id": 1, "method": "initialize", "params": {
        "clientInfo": {"name": "ohtty-test", "version": "1"},
        "capabilities": {"experimentalApi": True}}})
    assert "result" in receive(1)
    send({"method": "initialized"})
    send({"id": 2, "method": "mcpServerStatus/list", "params": {
        "serverName": "ohtty", "detail": "toolsAndAuthOnly"}})
    reply = receive(2)
    if "list_sessions" not in json.dumps(reply):
        raise RuntimeError("Codex did not discover ohtty tools: " + json.dumps(reply))
    print("Codex_ohtty_tools_verified", flush=True)

with subprocess.Popen([sys.argv[1], "app-server", *sys.argv[2:]], text=True,
                      stdin=subprocess.PIPE, stdout=subprocess.PIPE) as codex:
    try:
        probe(codex.stdout, codex.stdin)
    finally:
        codex.kill()
`
	if err := os.WriteFile(probe, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	command := strconv.Quote(python) + " " + strconv.Quote(probe) + " " + strconv.Quote(codex) + " --listen stdio://"
	if _, err := stream.Write([]byte(command + "\n")); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"pane": pane, "until": "text", "text": "Codex_ohtty_tools_verified", "timeout_ms": 20000})
	if result := ai(ipc.AICall{Method: "tool", Tool: "wait_for", Args: args}); result.Code != "" {
		query, _ := json.Marshal(map[string]any{"pane": pane, "lines": 30})
		output := ai(ipc.AICall{Method: "tool", Tool: "read_terminal", Args: query})
		t.Fatalf("Codex app-server MCP discovery: %+v\n%s", result, output.Data)
	}
	if at, err := os.ReadFile(marker); err != nil || string(at) != "verified" {
		t.Fatalf("Codex started MCP outside the PTY ancestry: %v", err)
	}
	t.Log("Codex app-server discovered ohtty tools from the verified PTY")
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	shared := exec.CommandContext(ctx, codex, "app-server", "--listen", "ws://"+address)
	if err := shared.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = shared.Process.Kill()
		_ = shared.Wait()
	}()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	const sharedProbe = `const deadline = Date.now() + 20000
const connect = () => {
  const socket = new WebSocket(process.argv[1])
  const send = value => socket.send(JSON.stringify(value))
  socket.addEventListener("open", () => send({id: 1, method: "initialize", params: {
    clientInfo: {name: "ohtty-test", version: "1"}, capabilities: {experimentalApi: true}}}))
  socket.addEventListener("error", () => {
    if (Date.now() > deadline) process.exit(1)
    setTimeout(connect, 50)
  })
  socket.addEventListener("message", ({data}) => {
    const response = JSON.parse(data)
    if (response.id === 1) {
      if (!response.result) throw new Error(data)
      send({method: "initialized"})
      send({id: 2, method: "mcpServerStatus/list", params: {
        serverName: "ohtty", detail: "toolsAndAuthOnly"}})
    }
    if (response.id === 2) {
      if (!data.includes("list_sessions")) throw new Error(data)
      socket.close()
      process.exit(0)
    }
  })
}
connect()
`
	if out, err := exec.CommandContext(ctx, node, "-e", sharedProbe, "ws://"+address).CombinedOutput(); err != nil {
		t.Fatalf("shared Codex app-server MCP discovery: %v\n%s", err, out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("shared Codex app-server inherited PTY authorization: %v", err)
	}
	t.Log("Shared Codex app-server discovered ohtty tools as an external client")
}

func verifyAIStdio(t *testing.T, binary, root, pane string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "mcp", "--data-dir", root)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer input.Close()
	scan := bufio.NewScanner(output)
	write := func(value string) {
		t.Helper()
		if _, err := io.WriteString(input, value+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	response := func(want string) {
		t.Helper()
		if !scan.Scan() || !strings.Contains(scan.Text(), want) {
			t.Fatalf("MCP response did not contain %q: %s (%v)", want, scan.Text(), scan.Err())
		}
	}
	write(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"fixture","version":"1"}}}`)
	response(`"protocolVersion":"2025-11-25"`)
	write(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	write(`{"jsonrpc":"2.0","id":"list","method":"tools/call","params":{"name":"list_sessions","arguments":{}}}`)
	response(pane)
}
