package hookconfig

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/pelletier/go-toml/v2"
	"github.com/tailscale/hujson"
)

//go:embed opencode_attention.js
var openCodeAttention []byte

// openCodeAttentionV2 is the plugin the previous release installed. It
// listened for session.idle, which OpenCode 2.1 no longer sends, so turns
// ended without an alert; an installed copy is offered an update.
//
//go:embed opencode_attention_v2.js
var openCodeAttentionV2 []byte

// openCodeAttentionV1 is the first release's plugin, which reported no
// session errors.
//
//go:embed opencode_attention_v1.js
var openCodeAttentionV1 []byte

// PreviewAgent prepares an explicit change to one CLI's user configuration.
func (c Config) PreviewAgent(agent string, undo bool) ([]Change, error) {
	return c.previewAgent(agent, undo, read)
}

func (c Config) previewAgent(agent string, undo bool, readConfig configReader) ([]Change, error) {
	change := func(path string, edit func([]byte) ([]byte, error)) ([]Change, error) {
		before, mode, exists, err := readConfig(path)
		if err != nil {
			return nil, err
		}
		after, err := edit(bytes.Clone(before))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if bytes.Equal(before, after) {
			return nil, nil
		}
		return []Change{{Path: path, Before: before, After: after, mode: mode, existed: exists, remove: after == nil}}, nil
	}
	// managed owns a dedicated file. Content written by an earlier release
	// is still ours and is replaced or removed like the current content.
	managed := func(path string, content []byte, earlier ...[]byte) ([]Change, error) {
		return change(path, func(before []byte) ([]byte, error) {
			ours := slices.ContainsFunc(earlier, func(old []byte) bool { return bytes.Equal(before, old) })
			if len(before) != 0 && !bytes.Equal(before, content) && !ours {
				return nil, errors.New("an existing file differs from the ohtty hook")
			}
			if undo {
				return nil, nil
			}
			return content, nil
		})
	}
	command := c.notifyCommand(agent)
	switch agent {
	case "qwen", "qwen-code":
		path := filepath.Join(c.agentConfigDir("QWEN_HOME", filepath.Join(c.Home, ".qwen")), "settings.json")
		return change(path, func(before []byte) ([]byte, error) {
			events := qwenHookEvents
			if c.earlier {
				events = qwenHookEvents[:5]
			}
			return editSettingsHooks(before, c.notifyCommand("qwen-code"), events, undo)
		})
	case "gemini":
		home := filepath.Join(c.Home, ".gemini")
		if dir := c.agentConfigDir("GEMINI_CLI_HOME", ""); dir != "" {
			home = filepath.Join(dir, ".gemini")
		}
		return change(filepath.Join(home, "settings.json"), func(before []byte) ([]byte, error) {
			return editSettingsHooks(before, command, geminiHookEvents, undo)
		})
	case "copilot":
		path := filepath.Join(c.agentConfigDir("COPILOT_HOME", filepath.Join(c.Home, ".copilot")), "hooks", "ohtty-attention.json")
		entry := map[string]any{"type": "command", "exec": c.Executable, "args": []string{"notify", "copilot"}, "timeoutSec": 2}
		// Copilot 1.0.118: Notification covers approval prompts and questions,
		// PostToolUse clears them, ErrorOccurred reports failed model calls.
		content := hookJSON(map[string]any{"version": 1, "hooks": map[string]any{
			"Stop":               []any{entry},
			"Notification":       []any{entry},
			"PostToolUse":        []any{entry},
			"PostToolUseFailure": []any{entry},
			"ErrorOccurred":      []any{entry},
			"UserPromptSubmit":   []any{entry},
			"SessionStart":       []any{entry},
		}})
		stopOnly := hookJSON(map[string]any{"version": 1, "hooks": map[string]any{"Stop": []any{entry}, "Notification": []any{entry}}})
		if c.earlier {
			content = stopOnly
		}
		return managed(path, content, stopOnly)
	case "cursor":
		// Cursor Agent has no approval or question event; stop reports the
		// end of a turn with status completed, aborted or error.
		return change(filepath.Join(c.Home, ".cursor", "hooks.json"), func(before []byte) ([]byte, error) {
			return editCursorHooks(before, command, undo, c.earlier)
		})
	case "kimi":
		path := filepath.Join(c.agentConfigDir("KIMI_SHARE_DIR", filepath.Join(c.Home, ".kimi")), "config.toml")
		return change(path, func(before []byte) ([]byte, error) {
			return editKimiHooks(before, command, undo, c.earlier)
		})
	case "goose":
		dir := filepath.Join(c.Home, ".agents", "plugins", "ohtty-attention")
		manifest, err := managed(filepath.Join(dir, "plugin.json"), hookJSON(map[string]string{
			"name": "ohtty-attention", "version": "1.0.0", "description": "Send Goose turn completion to ohtty",
		}))
		if err != nil {
			return nil, err
		}
		hook, err := managed(filepath.Join(dir, "hooks", "hooks.json"), hookJSON(map[string]any{"hooks": map[string]any{
			"Stop": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command, "timeout": 2}}}},
		}}))
		return append(manifest, hook...), err
	case "opencode", "opencode2":
		dir := filepath.Join(c.agentConfigDir("XDG_CONFIG_HOME", filepath.Join(c.Home, ".config")), "opencode")
		plugin := filepath.Join(dir, "ohtty-attention")
		manifest, err := managed(filepath.Join(plugin, "package.json"), hookJSON(map[string]any{
			"name": "ohtty-attention", "type": "module", "exports": map[string]string{"./tui": "./tui.js"},
		}))
		if err != nil {
			return nil, err
		}
		script, previous := template(openCodeAttention, c.Executable, agent), template(openCodeAttentionV2, c.Executable, agent)
		if c.earlier {
			script = previous
		}
		module, err := managed(filepath.Join(plugin, "tui.js"), script, previous, template(openCodeAttentionV1, c.Executable, agent))
		if err != nil {
			return nil, err
		}
		settings, err := change(filepath.Join(dir, "cli.json"), func(before []byte) ([]byte, error) {
			return editOpenCodePlugins(before, plugin, undo)
		})
		return append(append(manifest, module...), settings...), err
	}
	return c.previewMoreAgents(agent, undo, change, managed)
}

func (c Config) agentConfigDir(env, fallback string) string {
	if dir := os.Getenv(env); !c.Isolated && filepath.IsAbs(dir) {
		return dir
	}
	return fallback
}

func hookJSON(value any) []byte {
	data, _ := json.MarshalIndent(value, "", "  ")
	return append(data, '\n')
}

// kimiHooks lists Kimi CLI 1.50 events. Kimi has no approval event, so
// approvals stay with screen detection; questions run AskUserQuestion.
var kimiHooks = []struct{ event, matcher string }{
	{"Stop", ""}, {"StopFailure", ""}, {"UserPromptSubmit", ""}, {"SessionStart", ""},
	{"PreToolUse", "AskUserQuestion"}, {"PostToolUse", "AskUserQuestion"}, {"PostToolUseFailure", "AskUserQuestion"},
}

func editKimiHooks(data []byte, command string, undo, earlier bool) ([]byte, error) {
	// Releases before the question and error alerts wrote a single Stop block.
	legacy := fmt.Appendf(nil, "\n# ohtty-attention\n[[hooks]]\nevent = \"Stop\"\ncommand = %s\ntimeout = 2\n", jsonString(command))
	hooks := kimiHooks
	if earlier {
		hooks = kimiHooks[:1]
	}
	block := []byte("\n# ohtty-attention\n")
	for _, hook := range hooks {
		block = fmt.Appendf(block, "[[hooks]]\nevent = %q\n", hook.event)
		if hook.matcher != "" {
			block = fmt.Appendf(block, "matcher = %q\n", hook.matcher)
		}
		block = fmt.Appendf(block, "command = %s\ntimeout = 2\n", jsonString(command))
	}
	if !undo && bytes.Contains(data, block) {
		return data, nil
	}
	// The legacy block is a prefix of the current one, so remove the current
	// block first.
	next := bytes.Replace(bytes.Replace(data, block, nil, 1), legacy, nil, 1)
	if undo {
		return next, nil
	}
	next = append(bytes.Clone(next), block...)
	var config map[string]any
	if err := toml.Unmarshal(next, &config); err != nil {
		return nil, err
	}
	return next, nil
}

// cursorHookEvents lists Cursor's events; beforeSubmitPrompt clears the
// alerts of the previous turn. Earlier releases installed the first two.
var cursorHookEvents = []string{"stop", "sessionStart", "beforeSubmitPrompt"}

func editCursorHooks(data []byte, command string, undo, earlier bool) ([]byte, error) {
	if len(data) == 0 {
		if undo {
			return data, nil
		}
		data = []byte("{}\n")
	}
	value, err := hujson.Parse(data)
	if err != nil {
		return nil, err
	}
	standard := value.Clone()
	standard.Standardize()
	var config struct {
		Version *int
		Hooks   map[string][]struct{ Command string }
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
	if !undo && config.Version == nil {
		patch = append(patch, operation{"add", "/version", 1})
	}
	if !undo && config.Hooks == nil {
		patch = append(patch, operation{"add", "/hooks", map[string]any{}})
	}
	entry := map[string]any{"command": command, "timeout": 5}
	events := cursorHookEvents
	if earlier && !undo {
		events = events[:2]
	}
	for _, event := range events {
		path := "/hooks/" + event
		index := slices.IndexFunc(config.Hooks[event], func(hook struct{ Command string }) bool { return hook.Command == command })
		switch {
		case undo && index >= 0 && len(config.Hooks[event]) == 1:
			// Drop the event ohtty alone used, so a reinstall writes the
			// same bytes and an earlier release is recognised.
			patch = append(patch, operation{"remove", path, nil})
		case undo && index >= 0:
			patch = append(patch, operation{"remove", fmt.Sprintf("%s/%d", path, index), nil})
		case !undo && config.Hooks[event] == nil:
			patch = append(patch, operation{"add", path, []any{entry}})
		case !undo && index < 0:
			patch = append(patch, operation{"add", path + "/-", entry})
		}
	}
	if len(patch) == 0 {
		return data, nil
	}
	if err := value.Patch(hookJSON(patch)); err != nil {
		return nil, err
	}
	value.Format()
	return value.Pack(), nil
}

func editOpenCodePlugins(data []byte, plugin string, undo bool) ([]byte, error) {
	if len(data) == 0 {
		if undo {
			return data, nil
		}
		return hookJSON(map[string][]string{"plugins": {plugin}}), nil
	}
	parsed, err := hujson.Parse(data)
	if err != nil {
		return nil, err
	}
	object, ok := parsed.Value.(*hujson.Object)
	if !ok {
		return nil, errors.New("expected OpenCode CLI config object")
	}
	item := hujson.Value{Value: hujson.Literal(jsonString(plugin))}
	for i := range object.Members {
		member := &object.Members[i]
		keyword, _ := member.Name.Value.(hujson.Literal)
		if keyword.String() != "plugins" {
			continue
		}
		list, ok := member.Value.Value.(*hujson.Array)
		if !ok {
			return nil, errors.New("expected OpenCode plugins array")
		}
		for j, entry := range list.Elements {
			path, _ := entry.Value.(hujson.Literal)
			if path.String() != plugin {
				continue
			}
			if !undo {
				return data, nil
			}
			list.Elements = append(list.Elements[:j], list.Elements[j+1:]...)
			return parsed.Pack(), nil
		}
		if undo {
			return data, nil
		}
		list.Elements = append(list.Elements, item)
		return parsed.Pack(), nil
	}
	if undo {
		return data, nil
	}
	object.Members = append(object.Members, hujson.ObjectMember{
		Name:  hujson.Value{Value: hujson.String("plugins")},
		Value: hujson.Value{Value: &hujson.Array{Elements: []hujson.Value{item}}},
	})
	return parsed.Pack(), nil
}

// Qwen Code 0.29 reports approvals through PermissionRequest and, once the
// call awaits the user, Notification permission_prompt; StopFailure carries
// API and loop errors.
var qwenHookEvents = []string{"Stop", "PermissionRequest", "PostToolUse", "PostToolUseFailure", "PermissionDenied",
	"Notification", "StopFailure", "UserPromptSubmit", "SessionStart"}

// Gemini CLI 0.71 has no PermissionRequest; every confirmation, ask_user
// included, raises Notification ToolPermission.
var geminiHookEvents = []string{"AfterAgent", "Notification", "AfterTool", "BeforeAgent", "SessionStart"}

func editSettingsHooks(data []byte, command string, events []string, undo bool) ([]byte, error) {
	return editHookTable(data, "/hooks", command, events, undo)
}

// editHookTable edits a Claude Code style event table at root, which is
// "/hooks" in a settings file and "" in a file holding only the table.
func editHookTable(data []byte, root, command string, events []string, undo bool) ([]byte, error) {
	if len(data) == 0 {
		if undo {
			return data, nil
		}
		data = []byte("{}\n")
	}
	value, err := hujson.Parse(data)
	if err != nil {
		return nil, err
	}
	standard := value.Clone()
	standard.Standardize()
	group := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command}}}
	type operation struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value,omitempty"`
	}
	var patch []operation
	type rules map[string][]struct {
		Matcher string
		Hooks   []struct{ Type, Command string }
	}
	var table rules
	if found := standard.Find(root); found != nil {
		if err := json.Unmarshal(found.Pack(), &table); err != nil {
			return nil, err
		}
	}
	if root != "" && table == nil && !undo {
		patch = append(patch, operation{"add", root, map[string]any{}})
	}
	for _, event := range events {
		path := root + "/" + event
		index := -1
		for i, rule := range table[event] {
			if rule.Matcher == "" && len(rule.Hooks) == 1 && rule.Hooks[0].Type == "command" && rule.Hooks[0].Command == command {
				index = i
				break
			}
		}
		switch {
		case undo && index >= 0:
			patch = append(patch, operation{"remove", fmt.Sprintf("%s/%d", path, index), nil})
		case !undo && table[event] == nil:
			patch = append(patch, operation{"add", path, []any{group}})
		case !undo && index < 0:
			patch = append(patch, operation{"add", path + "/-", group})
		}
	}
	if len(patch) == 0 {
		return data, nil
	}
	if err := value.Patch(hookJSON(patch)); err != nil {
		return nil, err
	}
	value.Format()
	return value.Pack(), nil
}
