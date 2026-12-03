package hookconfig

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/tailscale/hujson"
	"go.yaml.in/yaml/v3"
)

//go:embed agent_extension.ts
var agentExtension []byte

//go:embed server_plugin.js
var serverPlugin []byte

//go:embed amp_plugin.ts
var ampPlugin []byte

// marker labels configuration ohtty adds to files it shares with the user.
const marker = "ohtty-attention"

// Event sets of the agents below. Each lists only events the agent's current
// release documents; Devin discards every hook when one event is unknown.
var (
	claudeLikeEvents  = []string{"Stop", "StopFailure", "PermissionRequest", "Notification", "PostToolUse", "PostToolUseFailure", "PermissionDenied", "SessionStart", "UserPromptSubmit"}
	openClaudeEvents  = append(append([]string(nil), claudeLikeEvents...), "Elicitation", "ElicitationResult")
	commandCodeEvents = []string{"Stop", "PostToolUse", "SessionStart"}
	augmentEvents     = []string{"Stop", "SessionStart", "PromptSubmit"}
	droidEvents       = []string{"Stop", "Notification", "PostToolUse", "SessionStart", "UserPromptSubmit"}
	devinEvents       = []string{"Stop", "PermissionRequest", "PostToolUse", "SessionStart", "UserPromptSubmit"}
	grokEvents        = []string{"Stop", "StopFailure", "Notification", "PostToolUse", "PostToolUseFailure", "PermissionDenied", "SessionStart", "UserPromptSubmit"}
	kiroEvents        = []string{"Stop", "PermissionRequest", "PostToolUse", "SessionStart", "UserPromptSubmit"}
	autohandEvents    = []string{"stop", "permission-request", "post-tool", "permission-denied", "session-error", "session-start", "pre-prompt"}
	hermesEvents      = []string{"post_llm_call", "api_request_error", "pre_approval_request", "post_approval_response", "on_human_input_request", "on_human_input_resolved", "on_session_start", "pre_llm_call"}
	vibeEvents        = []string{"notification", "session_start", "pre_agent", "post_tool"}
	jcodeEvents       = []string{"turn_end", "turn_start", "session_start", "post_tool"}
	clineEvents       = []string{"TaskComplete", "TaskError", "TaskStart", "UserPromptSubmit"}
	antigravityEvents = []string{"Stop", "SessionStart"}
	crushEvents       = []string{"TurnEnd", "StopFailure", "PermissionRequest", "PermissionResult", "SessionStart", "TurnStart"}
	zcodeEvents       = []string{"Stop", "PermissionRequest", "PostToolUse", "PostToolUseFailure", "SessionStart", "UserPromptSubmit"}
)

type editFunc func([]byte) ([]byte, error)

// previewMoreAgents prepares the hooks of agents added after the first
// release of global hooks. change edits a shared file; managed owns a file.
func (c Config) previewMoreAgents(agent string, undo bool,
	change func(string, func([]byte) ([]byte, error)) ([]Change, error),
	managed func(string, []byte, ...[]byte) ([]Change, error)) ([]Change, error) {
	command := c.notifyCommand(agent)
	home := func(env, fallback string) string { return c.agentConfigDir(env, filepath.Join(c.Home, fallback)) }
	settings := func(path string, events []string) ([]Change, error) {
		return change(path, func(before []byte) ([]byte, error) { return editSettingsHooks(before, command, events, undo) })
	}
	switch agent {
	case "openclaude":
		return settings(filepath.Join(home("OPENCLAUDE_CONFIG_DIR", ".openclaude"), "settings.json"), openClaudeEvents)
	case "codebuddy":
		return settings(filepath.Join(home("CODEBUDDY_CONFIG_DIR", ".codebuddy"), "settings.json"), claudeLikeEvents)
	case "qoder":
		return settings(filepath.Join(home("QODER_CONFIG_DIR", ".qoder"), "settings.json"), claudeLikeEvents)
	case "qoder-cn":
		return settings(filepath.Join(home("QODERCN_CONFIG_DIR", ".qoder-cn"), "settings.json"), claudeLikeEvents)
	case "zcode":
		return change(filepath.Join(c.Home, ".zcode", "cli", "config.json"), func(before []byte) ([]byte, error) {
			if undo {
				return editHookTable(before, "/hooks/events", command, zcodeEvents, true)
			}
			next, err := editJSONPointer(before, "/hooks", map[string]any{}, false, false)
			if err == nil {
				next, err = editJSONPointer(next, "/hooks/enabled", true, false, false)
			}
			if err != nil {
				return nil, err
			}
			return editHookTable(next, "/hooks/events", command, zcodeEvents, false)
		})
	case "command-code":
		return settings(filepath.Join(c.Home, ".commandcode", "settings.json"), commandCodeEvents)
	case "aug":
		return settings(filepath.Join(c.Home, ".augment", "settings.json"), augmentEvents)
	case "devin":
		return settings(filepath.Join(c.agentConfigDir("XDG_CONFIG_HOME", filepath.Join(c.Home, ".config")), "devin", "config.json"), devinEvents)
	case "droid":
		return change(filepath.Join(c.Home, ".factory", "hooks.json"), func(before []byte) ([]byte, error) {
			return editHookTable(before, "", command, droidEvents, undo)
		})
	case "grok":
		content, _ := editSettingsHooks(nil, command, grokEvents, false)
		return managed(filepath.Join(c.Home, ".grok", "hooks", marker+".json"), content)
	case "kiro":
		var hooks []any
		for _, event := range kiroEvents {
			hooks = append(hooks, map[string]any{"name": marker + "-" + strings.ToLower(event), "trigger": event,
				"action": map[string]any{"type": "command", "command": command}})
		}
		return managed(filepath.Join(c.Home, ".kiro", "hooks", marker+".json"), hookJSON(map[string]any{"version": "v1", "hooks": hooks}))
	case "antigravity":
		return change(filepath.Join(c.Home, ".gemini", "config", "hooks.json"), func(before []byte) ([]byte, error) {
			table := map[string]any{}
			for _, event := range antigravityEvents {
				table[event] = []any{map[string]any{"type": "command", "command": command}}
			}
			return editJSONKey(before, "/"+marker, table, undo)
		})
	case "autohand":
		return change(filepath.Join(home("AUTOHAND_HOME", ".autohand"), "config.json"), func(before []byte) ([]byte, error) {
			return editAutohandHooks(before, command, undo)
		})
	case "hermes":
		return change(filepath.Join(home("HERMES_HOME", ".hermes"), "config.yaml"), func(before []byte) ([]byte, error) {
			return editYAMLBlock(before, "hooks", hermesBlock(command), undo)
		})
	case "aider":
		return change(filepath.Join(c.Home, ".aider.conf.yml"), func(before []byte) ([]byte, error) {
			block := fmt.Sprintf("# %s\nnotifications: true\nnotifications-command: %s\n", marker, yamlString(command+" </dev/null"))
			return editYAMLBlock(before, "notifications-command", block, undo)
		})
	case "mistral-vibe":
		return change(filepath.Join(home("VIBE_HOME", ".vibe"), "hooks.toml"), func(before []byte) ([]byte, error) {
			return editTOMLBlock(before, vibeBlock(command), undo)
		})
	case "jcode":
		return change(filepath.Join(c.Home, ".jcode", "config.toml"), func(before []byte) ([]byte, error) {
			return editJcodeHooks(before, command, undo)
		})
	case "cline":
		dir := filepath.Join(home("CLINE_DIR", ".cline"), "hooks")
		var changes []Change
		for _, event := range clineEvents {
			// Cline runs the executable named after the event; the event name
			// reaches ohtty through OHTTY_HOOK_EVENT.
			script := fmt.Sprintf("#!/bin/sh\n# %s\nOHTTY_HOOK_EVENT=%s exec %s\n", marker, event, command)
			path := filepath.Join(dir, event)
			if runtime.GOOS == "windows" {
				// Cline CLI discovers both filenames. Retire only our exact
				// legacy shell script so the same event does not fire twice.
				legacy, err := change(path, func(before []byte) ([]byte, error) {
					if bytes.Equal(before, []byte(script)) {
						return nil, nil
					}
					return before, nil
				})
				if err != nil {
					return nil, err
				}
				changes = append(changes, legacy...)
				path += ".cjs"
				script = fmt.Sprintf(`// %s
const { spawn } = require("node:child_process");
process.env.OHTTY_HOOK_EVENT = %s;
const child = spawn(%s, ["notify", "cline"], { stdio: "inherit", windowsHide: true });
child.on("exit", code => { process.exitCode = code ?? 1; });
`, marker, jsonString(event), jsonString(c.Executable))
			}
			created, err := managed(path, []byte(script))
			if err != nil {
				return nil, err
			}
			for i := range created {
				if runtime.GOOS != "windows" && !created[i].existed {
					created[i].mode = 0700
				}
			}
			changes = append(changes, created...)
		}
		return changes, nil
	case "pi", "omp":
		dir := filepath.Join(c.Home, ".pi", "agent")
		if agent == "omp" {
			dir = filepath.Join(c.Home, ".omp", "agent")
		}
		if env := os.Getenv("PI_CODING_AGENT_DIR"); agent == "pi" && !c.Isolated && filepath.IsAbs(env) {
			dir = env
		}
		return managed(filepath.Join(dir, "extensions", marker+".ts"), template(agentExtension, c.Executable, agent))
	case "crush":
		dir := filepath.Join(c.agentConfigDir("XDG_CONFIG_HOME", filepath.Join(c.Home, ".config")), "crush")
		if env := os.Getenv("CRUSH_GLOBAL_CONFIG"); !c.Isolated && filepath.IsAbs(env) {
			dir = env
		}
		var lines []string
		for _, event := range crushEvents {
			lines = append(lines, fmt.Sprintf("hook add %s --name %s --timeout 10 --command %s", event, marker, shellQuote(command)))
		}
		return change(filepath.Join(dir, "crushrc"), func(before []byte) ([]byte, error) {
			return editMarkedLines(before, lines, undo), nil
		})
	case "amp":
		dir := filepath.Join(c.agentConfigDir("XDG_CONFIG_HOME", filepath.Join(c.Home, ".config")), "amp", "plugins")
		return managed(filepath.Join(dir, marker+".ts"), template(ampPlugin, c.Executable, agent))
	case "mimo-code", "kilo":
		dir := filepath.Join(c.agentConfigDir("XDG_CONFIG_HOME", filepath.Join(c.Home, ".config")), "mimocode", "plugins")
		if agent == "kilo" {
			dir = filepath.Join(c.agentConfigDir("XDG_CONFIG_HOME", filepath.Join(c.Home, ".config")), "kilo", "plugin")
		}
		return managed(filepath.Join(dir, marker+".js"), template(serverPlugin, c.Executable, agent))
	}
	return nil, fmt.Errorf("unsupported agent %q", agent)
}

func template(source []byte, executable, agent string) []byte {
	script := bytes.ReplaceAll(source, []byte("OHTTY_EXECUTABLE"), jsonString(executable))
	return bytes.ReplaceAll(script, []byte("OHTTY_AGENT"), jsonString(agent))
}

// editJSONKey adds value at path in a JSON object, replacing a different
// value, or removes it.
func editJSONKey(data []byte, path string, value any, undo bool) ([]byte, error) {
	return editJSONPointer(data, path, value, undo, true)
}

// editJSONPointer edits the JSON value at path. Without replace, a value the
// file already holds is left alone.
func editJSONPointer(data []byte, path string, value any, undo, replace bool) ([]byte, error) {
	if len(data) == 0 {
		if undo {
			return data, nil
		}
		data = []byte("{}\n")
	}
	parsed, err := hujson.Parse(data)
	if err != nil {
		return nil, err
	}
	want, _ := json.Marshal(value)
	op := ""
	existing := parsed.Find(path)
	switch {
	case undo && existing != nil:
		op = `[{"op":"remove","path":` + string(jsonString(path)) + `}]`
	case !undo && existing == nil:
		op = `[{"op":"add","path":` + string(jsonString(path)) + `,"value":` + string(want) + `}]`
	case !undo && replace:
		current := existing.Clone()
		current.Standardize()
		if !jsonEqual(current.Pack(), want) {
			op = `[{"op":"replace","path":` + string(jsonString(path)) + `,"value":` + string(want) + `}]`
		}
	}
	if op == "" {
		return data, nil
	}
	if err := parsed.Patch([]byte(op)); err != nil {
		return nil, err
	}
	parsed.Format()
	return parsed.Pack(), nil
}

func jsonEqual(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && fmt.Sprint(x) == fmt.Sprint(y)
}

// editAutohandHooks keeps one entry per event in hooks.hooks, marked by the
// ohtty command, and turns hooks on when the file has never set them.
func editAutohandHooks(data []byte, command string, undo bool) ([]byte, error) {
	if len(data) == 0 {
		if undo {
			return data, nil
		}
		data = []byte("{}\n")
	}
	parsed, err := hujson.Parse(data)
	if err != nil {
		return nil, err
	}
	standard := parsed.Clone()
	standard.Standardize()
	var config struct {
		Hooks *struct {
			Enabled *bool
			Hooks   []struct{ Event, Command string }
		}
	}
	if err := json.Unmarshal(standard.Pack(), &config); err != nil {
		return nil, err
	}
	type operation struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value,omitempty"`
	}
	var patch []operation
	have := map[string]bool{}
	if config.Hooks != nil {
		for i := len(config.Hooks.Hooks) - 1; i >= 0; i-- {
			if config.Hooks.Hooks[i].Command == command {
				if undo {
					patch = append(patch, operation{"remove", fmt.Sprintf("/hooks/hooks/%d", i), nil})
				}
				have[config.Hooks.Hooks[i].Event] = true
			}
		}
	}
	if !undo {
		switch {
		case config.Hooks == nil:
			patch = append(patch, operation{"add", "/hooks", map[string]any{"enabled": true, "hooks": []any{}}})
		case config.Hooks.Hooks == nil:
			patch = append(patch, operation{"add", "/hooks/hooks", []any{}})
		}
		if config.Hooks != nil && config.Hooks.Enabled == nil {
			patch = append(patch, operation{"add", "/hooks/enabled", true})
		}
		for _, event := range autohandEvents {
			if !have[event] {
				patch = append(patch, operation{"add", "/hooks/hooks/-", map[string]any{"event": event, "command": command, "async": true}})
			}
		}
	}
	if len(patch) == 0 {
		return data, nil
	}
	if err := parsed.Patch(hookJSON(patch)); err != nil {
		return nil, err
	}
	parsed.Format()
	return parsed.Pack(), nil
}

func hermesBlock(command string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\nhooks:\n", marker)
	for _, event := range hermesEvents {
		fmt.Fprintf(&b, "  %s:\n    - command: %s\n", event, yamlString(command))
	}
	return b.String()
}

func vibeBlock(command string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", marker)
	for _, event := range vibeEvents {
		fmt.Fprintf(&b, "[[hooks]]\nname = %q\ntype = %q\ncommand = %s\n", marker+"-"+strings.ReplaceAll(event, "_", "-"), event, jsonString(command))
	}
	return b.String()
}

func yamlString(value string) string {
	out, _ := yaml.Marshal(value)
	return strings.TrimSpace(string(out))
}

// editYAMLBlock appends block to a YAML file whose top level lacks key. A key
// the user already set is theirs to merge, so the edit stops there.
func editYAMLBlock(data []byte, key, block string, undo bool) ([]byte, error) {
	section := []byte("\n" + block)
	if bytes.Contains(data, section) {
		if undo {
			return bytes.Replace(data, section, nil, 1), nil
		}
		return data, nil
	}
	if undo {
		return data, nil
	}
	var top map[string]any
	if err := yaml.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	if _, found := top[key]; found {
		return nil, fmt.Errorf("%s is already set; add the ohtty entries to it by hand", key)
	}
	next := append(bytes.Clone(data), section...)
	if err := yaml.Unmarshal(next, &top); err != nil {
		return nil, err
	}
	return next, nil
}

func editTOMLBlock(data []byte, block string, undo bool) ([]byte, error) {
	section := []byte("\n" + block)
	if bytes.Contains(data, section) {
		if undo {
			return bytes.Replace(data, section, nil, 1), nil
		}
		return data, nil
	}
	if undo {
		return data, nil
	}
	next := append(bytes.Clone(data), section...)
	var config map[string]any
	if err := toml.Unmarshal(next, &config); err != nil {
		return nil, err
	}
	return next, nil
}

// editJcodeHooks adds marked keys under jcode's [hooks] table, creating the
// table when the file has none.
func editJcodeHooks(data []byte, command string, undo bool) ([]byte, error) {
	suffix := " # " + marker
	var lines []string
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if !strings.HasSuffix(strings.TrimRight(line, "\n"), suffix) {
			lines = append(lines, line)
		}
	}
	stripped := strings.Join(lines, "")
	if trimmed := strings.TrimRight(stripped, "\n"); trimmed != "" {
		stripped = trimmed + "\n"
	} else {
		stripped = ""
	}
	if undo {
		if len(data) > 0 && string(data) != stripped && strings.TrimRight(string(data), "\n")+"\n" == stripped {
			return data, nil
		}
		return []byte(stripped), nil
	}
	var entries strings.Builder
	for _, event := range jcodeEvents {
		fmt.Fprintf(&entries, "%s = %s%s\n", event, jsonString(command), suffix)
	}
	var next string
	if index := strings.Index("\n"+stripped, "\n[hooks]\n"); index >= 0 {
		at := index + len("[hooks]\n")
		next = stripped[:at] + entries.String() + stripped[at:]
	} else {
		separator := ""
		if stripped != "" {
			separator = "\n"
		}
		next = stripped + separator + "[hooks]" + suffix + "\n" + entries.String()
	}
	var config map[string]any
	if err := toml.Unmarshal([]byte(next), &config); err != nil {
		return nil, errors.New("[hooks] in the jcode configuration already sets these events; add ohtty by hand")
	}
	if next == string(data) {
		return data, nil
	}
	return []byte(next), nil
}

func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", "'\\''") + "'"
}

// editMarkedLines replaces the lines ohtty added to a line-oriented file,
// each ending in a marker comment, with lines; undo only removes them.
func editMarkedLines(data []byte, lines []string, undo bool) []byte {
	suffix := " # " + marker
	var kept []string
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if line != "" && !strings.HasSuffix(strings.TrimRight(line, "\r\n"), suffix) {
			kept = append(kept, line)
		}
	}
	next := strings.Join(kept, "")
	if !undo {
		if next != "" && !strings.HasSuffix(next, "\n") {
			next += "\n"
		}
		for _, line := range lines {
			next += line + suffix + "\n"
		}
	}
	if next == string(data) {
		return data
	}
	return []byte(next)
}
