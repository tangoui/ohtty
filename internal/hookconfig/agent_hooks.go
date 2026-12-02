package hookconfig

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
	"github.com/tailscale/hujson"
)

//go:embed opencode_attention.js
var openCodeAttention []byte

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
	managed := func(path string, content []byte) ([]Change, error) {
		return change(path, func(before []byte) ([]byte, error) {
			if len(before) != 0 && !bytes.Equal(before, content) {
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
			return editQwenHooks(before, c.notifyCommand("qwen-code"), undo)
		})
	case "copilot":
		path := filepath.Join(c.agentConfigDir("COPILOT_HOME", filepath.Join(c.Home, ".copilot")), "hooks", "ohtty-attention.json")
		entry := map[string]any{"type": "command", "exec": c.Executable, "args": []string{"notify", "copilot"}, "timeoutSec": 2}
		content := hookJSON(map[string]any{"version": 1, "hooks": map[string]any{
			"Stop":         []any{entry},
			"Notification": []any{entry},
		}})
		return managed(path, content)
	case "kimi":
		path := filepath.Join(c.agentConfigDir("KIMI_SHARE_DIR", filepath.Join(c.Home, ".kimi")), "config.toml")
		return change(path, func(before []byte) ([]byte, error) {
			return editKimiStop(before, command, undo)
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
		script := bytes.ReplaceAll(openCodeAttention, []byte("OHTTY_EXECUTABLE"), jsonString(c.Executable))
		script = bytes.ReplaceAll(script, []byte("OHTTY_AGENT"), jsonString(agent))
		module, err := managed(filepath.Join(plugin, "tui.js"), script)
		if err != nil {
			return nil, err
		}
		settings, err := change(filepath.Join(dir, "cli.json"), func(before []byte) ([]byte, error) {
			return editOpenCodePlugins(before, plugin, undo)
		})
		return append(append(manifest, module...), settings...), err
	}
	return nil, fmt.Errorf("unsupported agent %q", agent)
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

func editKimiStop(data []byte, command string, undo bool) ([]byte, error) {
	block := fmt.Appendf(nil, "\n# ohtty-attention\n[[hooks]]\nevent = \"Stop\"\ncommand = %s\ntimeout = 2\n", jsonString(command))
	if undo {
		return bytes.Replace(data, block, nil, 1), nil
	}
	if bytes.Contains(data, block) {
		return data, nil
	}
	next := append(bytes.Clone(data), block...)
	var config map[string]any
	if err := toml.Unmarshal(next, &config); err != nil {
		return nil, err
	}
	return next, nil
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

func editQwenHooks(data []byte, command string, undo bool) ([]byte, error) {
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
	var config struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal(standard.Pack(), &config); err != nil {
		return nil, err
	}
	if config.Hooks == nil && !undo {
		patch = append(patch, operation{"add", "/hooks", map[string]any{}})
	}
	for _, event := range []string{"Stop", "PermissionRequest", "PostToolUse", "PostToolUseFailure", "PermissionDenied"} {
		path := "/hooks/" + event
		index := -1
		for i, rule := range config.Hooks[event] {
			if rule.Matcher == "" && len(rule.Hooks) == 1 && rule.Hooks[0].Type == "command" && rule.Hooks[0].Command == command {
				index = i
				break
			}
		}
		switch {
		case undo && index >= 0:
			patch = append(patch, operation{"remove", fmt.Sprintf("%s/%d", path, index), nil})
		case !undo && config.Hooks[event] == nil:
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
