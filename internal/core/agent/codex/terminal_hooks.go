package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
)

type TerminalHook struct {
	Event       string `json:"eventName"`
	Command     string `json:"command"`
	Hash        string `json:"currentHash"`
	Key         string `json:"key"`
	Source      string `json:"source"`
	SourcePath  string `json:"sourcePath"`
	HandlerType string `json:"handlerType"`
	Matcher     string `json:"matcher"`
	Status      string `json:"statusMessage"`
	Timeout     int    `json:"timeoutSec"`
	Async       bool   `json:"async"`
	Enabled     bool   `json:"enabled"`
	Managed     bool   `json:"isManaged"`
	PluginID    string `json:"pluginId"`
}

func terminalHookCommands(executable string) []TerminalHook {
	command := terminalHookCommand(executable)
	if command == "" {
		return nil
	}
	return []TerminalHook{
		localHook("sessionStart", "session_start", command),
		localHook("stop", "stop", command),
		localHook("permissionRequest", "permission_request", command),
		localHook("postToolUse", "post_tool_use", command),
		localHook("userPromptSubmit", "user_prompt_submit", command),
	}
}

func localHook(event, key, command string) TerminalHook {
	// Codex names the file of hooks given with -c flags this way, on drive
	// C: on Windows.
	path := "/<session-flags>/config.toml"
	if runtime.GOOS == "windows" {
		path = `C:\<session-flags>\config.toml`
	}
	return TerminalHook{Event: event, Key: path + ":" + key + ":0:0",
		Source: "sessionFlags", SourcePath: path, Command: command,
		HandlerType: "command", Timeout: 2, Enabled: true}
}

var hookHashFormat = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func matchTerminalHooks(want, actual []TerminalHook) ([]TerminalHook, error) {
	var matches []TerminalHook
	for _, hook := range actual {
		if hook.Source != "sessionFlags" {
			continue
		}
		if len(matches) == len(want) {
			return nil, errors.New("unexpected per-launch hook")
		}
		var match bool
		for _, expected := range want {
			if hook.Key == expected.Key {
				hash := hook.Hash
				hook.Hash = ""
				if hook != expected || !hookHashFormat.MatchString(hash) {
					return nil, errors.New("Codex hook declaration did not match")
				}
				hook.Hash = hash
				for _, previous := range matches {
					if previous.Key == hook.Key {
						return nil, errors.New("duplicate per-launch hook")
					}
				}
				matches = append(matches, hook)
				match = true
				break
			}
		}
		if !match {
			return nil, errors.New("unexpected per-launch hook declaration")
		}
	}
	if len(matches) != len(want) {
		return nil, errors.New("Codex does not expose the requested hooks")
	}
	// The consent fingerprint is independent of the order returned by Codex.
	ordered := make([]TerminalHook, 0, len(want))
	for _, expected := range want {
		for _, match := range matches {
			if match.Key == expected.Key {
				ordered = append(ordered, match)
			}
		}
	}
	return ordered, nil
}

func terminalHookArgs(declarations []TerminalHook) []string {
	args := make([]string, 0, 2*len(declarations))
	for _, hook := range declarations {
		event := strings.ToUpper(hook.Event[:1]) + hook.Event[1:]
		args = append(args, "-c", fmt.Sprintf(`hooks.%s=[{hooks=[{type="command",command=%s,timeout=2}]}]`,
			event, tomlString(hook.Command)))
	}
	return args
}

func HookFingerprint(declarations []TerminalHook) string {
	payload, _ := json.Marshal(declarations)
	return fmt.Sprintf("%x", sha256.Sum256(payload))
}

func TrustedTerminalArgs(hooks []TerminalHook, executable, consent string) []string {
	if consent == "" {
		return nil
	}
	want := terminalHookCommands(executable)
	matched, err := matchTerminalHooks(want, hooks)
	if err != nil || HookFingerprint(matched) != consent {
		return nil
	}
	var states []string
	for _, hook := range matched {
		states = append(states, tomlString(hook.Key)+"={trusted_hash="+tomlString(hook.Hash)+"}")
	}
	return append(terminalHookArgs(want), "-c", "hooks.state={"+strings.Join(states, ",")+"}")
}

// tomlString encodes value as a TOML basic string for Codex's -c flags.
// Codex reads a -c value that uses the \\ escape as a plain string
// ("C:\\Users\\..." breaks notify on Windows), so backslashes are written
// \u005C, like control characters.
func tomlString(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\' || r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func TerminalHookPreview(ctx context.Context, request agent.StartRequest, executable string) ([]TerminalHook, error) {
	want := terminalHookCommands(executable)
	if len(want) == 0 {
		return nil, errors.New("Codex hook commands cannot name ohtty's path")
	}
	var result struct {
		Data []struct {
			CWD    string
			Hooks  []TerminalHook
			Errors []string
		}
	}
	config := map[string]any{"cwds": []string{request.Directory}}
	if err := terminalConfigRPC(ctx, request, terminalHookArgs(want), "hooks/list", config, &result); err != nil {
		return nil, err
	}
	if len(result.Data) != 1 || len(result.Data[0].Errors) != 0 {
		return nil, errors.New("Codex could not list the per-launch hooks")
	}
	return matchTerminalHooks(want, result.Data[0].Hooks)
}

func TerminalNotifyArgs(ctx context.Context, request agent.StartRequest, executable string) []string {
	var result struct {
		Config struct {
			Notify []string
		}
	}
	if err := terminalConfigRPC(ctx, request, nil, "config/read", map[string]any{"cwd": request.Directory}, &result); err != nil {
		return nil
	}
	current := result.Config.Notify
	argv := []string{executable, "notify", "codex"}
	if len(current) > 0 {
		same := filepath.Clean(current[0]) == filepath.Clean(executable)
		if same && len(current) >= 2 && (current[1] == "notify" || current[1] == "notify-chain") {
			return nil
		}
		argv = append([]string{executable, "notify-chain"}, current...)
	}
	values := make([]string, len(argv))
	for i, arg := range argv {
		values[i] = tomlString(arg)
	}
	return []string{"-c", "notify=[" + strings.Join(values, ",") + "]"}
}

func terminalConfigRPC(ctx context.Context, request agent.StartRequest, flags []string, method string, params any, result any) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	process, err := agent.StartJSONProcess(ctx, request, append([]string{"app-server", "--listen", "stdio://"}, flags...))
	if err != nil {
		return err
	}
	answers := make(chan json.RawMessage, 2)
	go process.Read(func(raw json.RawMessage) {
		var response struct{ ID int }
		if json.Unmarshal(raw, &response) == nil && (response.ID == 1 || response.ID == 2) {
			select {
			case answers <- append(json.RawMessage(nil), raw...):
			case <-ctx.Done():
			}
		}
	})
	call := func(id int, method string, params any, out any) error {
		if err := process.Write(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-process.Done():
			return errors.New("Codex configuration probe exited")
		case raw := <-answers:
			var response struct {
				ID     int
				Result json.RawMessage
				Error  json.RawMessage
			}
			if err := json.Unmarshal(raw, &response); err != nil || response.ID != id || len(response.Error) != 0 || len(response.Result) == 0 {
				return errors.New("Codex did not return the requested configuration")
			}
			return json.Unmarshal(response.Result, out)
		}
	}
	var identity struct{ CodexHome string }
	info := map[string]any{"clientInfo": map[string]string{"name": "ohtty", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}
	if err := call(1, "initialize", info, &identity); err != nil {
		return err
	}
	if err := process.Write(map[string]string{"method": "initialized"}); err != nil {
		return err
	}
	return call(2, method, params, result)
}
