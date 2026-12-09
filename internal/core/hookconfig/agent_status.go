package hookconfig

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/tailscale/hujson"
	"go.yaml.in/yaml/v3"
)

type AgentHookState string

const (
	HookInstalled     AgentHookState = "installed"
	HookNotInstalled  AgentHookState = "notInstalled"
	HookNeedsUpdate   AgentHookState = "needsUpdate"
	HookRewritten     AgentHookState = "rewritten"
	HookMissingTarget AgentHookState = "missingTarget"
	HookCheckFailed   AgentHookState = "checkFailed"
)

type AgentHookStatus struct {
	State  AgentHookState
	Detail string
}

type hookSnapshot map[string]Change

func (s hookSnapshot) read(path string) ([]byte, os.FileMode, bool, error) {
	if file, ok := s[path]; ok {
		return file.Before, file.mode, file.existed, nil
	}
	data, mode, exists, err := read(path)
	if err == nil {
		s[path] = Change{Path: path, Before: data, mode: mode, existed: exists}
	}
	return data, mode, exists, err
}

func (c Config) previewFor(agent string, undo bool, readConfig configReader) ([]Change, error) {
	if agent == "claude" || agent == "codex" {
		return c.previewPrimary(agent, undo, readConfig)
	}
	return c.previewAgent(agent, undo, readConfig)
}

func (c Config) AgentStatus(agent string) AgentHookStatus {
	files := make(hookSnapshot)
	install, installErr := c.previewFor(agent, false, files.read)
	if target, _ := c.previousTarget(agent, files); target != "" {
		if !canExecute(target) {
			return AgentHookStatus{HookMissingTarget, target}
		}
		return AgentHookStatus{HookNeedsUpdate, target}
	}
	if installErr != nil {
		for path, file := range files {
			// A dedicated plugin file is owned by ohtty. Divergent content
			// remains untouched and is surfaced on the corresponding row.
			if file.existed && (strings.Contains(filepath.ToSlash(path), "/ohtty-attention/") ||
				filepath.Base(path) == "ohtty-attention.json") {
				return AgentHookStatus{HookRewritten, installErr.Error()}
			}
		}
		return AgentHookStatus{HookCheckFailed, installErr.Error()}
	}
	if agent == "codex" {
		health, err := c.Health()
		switch {
		case err != nil:
			return AgentHookStatus{HookCheckFailed, err.Error()}
		case health.Rewritten:
			return AgentHookStatus{HookRewritten, health.Target}
		case health.Chain && !health.OriginalExecutable:
			return AgentHookStatus{HookNeedsUpdate, health.Original}
		}
	}
	if len(install) == 0 {
		if !canExecute(c.Executable) {
			return AgentHookStatus{HookMissingTarget, c.Executable}
		}
		return AgentHookStatus{State: HookInstalled}
	}
	if _, err := os.Stat(c.agentReceipt(agent)); err == nil {
		if c.earlierRelease(agent, files) {
			return AgentHookStatus{State: HookNeedsUpdate}
		}
		return AgentHookStatus{State: HookRewritten}
	}
	remove, err := c.previewFor(agent, true, files.read)
	if err != nil {
		return AgentHookStatus{HookCheckFailed, err.Error()}
	}
	if len(remove) > 0 {
		return AgentHookStatus{State: HookNeedsUpdate}
	}
	return AgentHookStatus{State: HookNotInstalled}
}

func (c Config) PreviewAgentChange(agent string, undo bool) ([]Change, error) {
	files := make(hookSnapshot)
	changes, err := c.previewFor(agent, undo, files.read)
	target, previous := c.previousTarget(agent, files)
	if target == "" {
		return changes, err
	}
	if undo {
		return previous, nil
	}
	// Compose removal of the previous hook and installation of the new one
	// against the same snapshot so only one checked write occurs per file.
	replacements := make(map[string]Change, len(previous))
	for _, change := range previous {
		replacements[change.Path] = change
	}
	changes, err = c.previewFor(agent, false, func(path string) ([]byte, os.FileMode, bool, error) {
		if change, ok := replacements[path]; ok {
			return change.After, change.mode, !change.remove, nil
		}
		return files.read(path)
	})
	if err != nil {
		return nil, err
	}
	for i := range changes {
		change := &changes[i]
		old := files[change.Path]
		change.Before, change.existed = old.Before, old.existed
		// A simulated removal can select a creation mode. An update must
		// validate and preserve the permissions of the real file.
		if old.existed {
			change.mode = old.mode
		}
		delete(replacements, change.Path)
	}
	for _, change := range replacements {
		changes = append(changes, change)
	}
	return slices.DeleteFunc(changes, func(change Change) bool {
		return change.existed == !change.remove && bytes.Equal(change.Before, change.After)
	}), nil
}

func (c Config) agentReceipt(agent string) string {
	return filepath.Join(c.Root, "agent-hook-state", agent+".installed")
}

func (c Config) ApplyAgentChange(agent string, changes []Change, undo bool) error {
	if len(changes) == 0 {
		return nil
	}
	receipt := c.agentReceipt(agent)
	data, mode, exists, err := read(receipt)
	if err != nil {
		return err
	}
	if undo == exists {
		var next []byte
		if !undo {
			next = []byte("installed\n")
		}
		changes = append(slices.Clone(changes), Change{
			Path: receipt, Before: data, After: next, existed: exists, mode: mode, remove: undo,
		})
	}
	return c.Apply(changes)
}

func (c Config) previousTarget(agent string, files hookSnapshot) (string, []Change) {
	var targets []string
	add := func(program string) {
		if program != c.Executable && filepath.IsAbs(program) &&
			(filepath.Base(program) == filepath.Base(c.Executable) || strings.EqualFold(filepath.Base(program), "ohtty")) {
			targets = append(targets, program)
		}
	}
	for path, file := range files {
		var value any
		switch filepath.Ext(path) {
		case ".json":
			if parsed, err := hujson.Standardize(file.Before); err == nil {
				_ = json.Unmarshal(parsed, &value)
			}
		case ".toml":
			var table map[string]any
			if toml.Unmarshal(file.Before, &table) == nil {
				value = table
			}
			if agent == "codex" {
				if argv, err := codexNotify(file.Before); err == nil && len(argv) > 0 && managedNotify(argv, argv[0]) {
					add(argv[0])
				}
			}
		case ".yaml", ".yml":
			var document any
			if yaml.Unmarshal(file.Before, &document) == nil {
				value = document
			}
		case "":
			// Cline's hook scripts end in `exec <command>`; crushrc lines
			// pass it as `--command '<command>'`.
			for _, line := range strings.Split(string(file.Before), "\n") {
				if _, command, ok := strings.Cut(line, " exec "); ok {
					hookTargets(command, agent, add)
				}
				if _, argument, ok := strings.Cut(strings.TrimSuffix(line, " # "+marker), " --command "); ok {
					hookTargets(shellUnquote(argument), agent, add)
				}
			}
		case ".js", ".ts", ".cjs":
			if _, body, ok := bytes.Cut(file.Before, []byte("spawn(")); ok {
				var program string
				if json.NewDecoder(bytes.NewReader(body)).Decode(&program) == nil {
					add(program)
				}
			}
		}
		hookTargets(value, agent, add)
	}
	slices.Sort(targets)
	for _, target := range slices.Compact(targets) {
		old := c
		old.Executable = target
		if changes, err := old.previewFor(agent, true, files.read); err == nil && len(changes) > 0 {
			return target, changes
		}
	}
	return "", nil
}

func hookTargets(value any, agent string, add func(string)) {
	switch value := value.(type) {
	case map[string]any:
		if agent == "copilot" {
			if program, ok := value["exec"].(string); ok {
				if args, ok := value["args"].([]any); ok && len(args) == 2 && args[0] == "notify" && args[1] == "copilot" {
					add(program)
				}
			}
		}
		for _, child := range value {
			hookTargets(child, agent, add)
		}
	case []any:
		for _, child := range value {
			hookTargets(child, agent, add)
		}
	case string:
		// Aider's notifications command closes its stdin.
		value = strings.TrimSuffix(value, " </dev/null")
		end := "' notify " + agent
		if strings.HasPrefix(value, "'") && strings.HasSuffix(value, end) {
			add(strings.ReplaceAll(strings.TrimSuffix(value[1:], end), "'\\''", "'"))
		}
	}
}

// earlierRelease reports whether the files hold exactly what the previous
// release installed: removing the hooks and installing that release's set
// reproduces every file.
func (c Config) earlierRelease(agent string, files hookSnapshot) bool {
	if agent == "cursor" {
		return c.cursorEarlierRelease(files)
	}
	removed, err := c.previewFor(agent, true, files.read)
	if err != nil || len(removed) == 0 {
		return false
	}
	stripped := make(map[string]Change, len(removed))
	for _, change := range removed {
		stripped[change.Path] = change
	}
	earlier := c
	earlier.earlier = true
	reinstalled, err := earlier.previewFor(agent, false, func(path string) ([]byte, os.FileMode, bool, error) {
		if change, ok := stripped[path]; ok {
			return change.After, change.mode, !change.remove, nil
		}
		return files.read(path)
	})
	if err != nil || len(reinstalled) == 0 {
		return false
	}
	for _, change := range reinstalled {
		if !bytes.Equal(change.After, files[change.Path].Before) {
			return false
		}
	}
	return true
}

// shellUnquote reverses shellQuote.
func shellUnquote(word string) string {
	if len(word) < 2 || word[0] != '\'' || word[len(word)-1] != '\'' {
		return ""
	}
	return strings.ReplaceAll(word[1:len(word)-1], "'\\''", "'")
}

// cursorEarlierRelease reports hooks.json files where ohtty's command sits
// only under the events earlier releases installed. Other tools append their
// own entries around ohtty's, so the bytes cannot be compared.
func (c Config) cursorEarlierRelease(files hookSnapshot) bool {
	data, _, exists, err := files.read(filepath.Join(c.Home, ".cursor", "hooks.json"))
	if err != nil || !exists {
		return false
	}
	value, err := hujson.Parse(data)
	if err != nil {
		return false
	}
	value.Standardize()
	var config struct {
		Hooks map[string][]struct{ Command string }
	}
	if json.Unmarshal(value.Pack(), &config) != nil {
		return false
	}
	command := c.notifyCommand("cursor")
	for i, event := range cursorHookEvents {
		ours := slices.ContainsFunc(config.Hooks[event], func(hook struct{ Command string }) bool { return hook.Command == command })
		if ours != (i < 2) {
			return false
		}
	}
	return true
}
