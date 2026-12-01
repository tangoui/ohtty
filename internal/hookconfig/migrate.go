package hookconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"
)

const legacyApp = "ohssh.app"
const legacyExecutable = "/Applications/ohssh.app/Contents/MacOS/ohssh"

var migrationFiles = []string{".claude/settings.json", ".codex/hooks.json", ".codex/config.toml"}

// LegacyEntryUnused also checks commands outside the managed forms. An
// unrecognized reference should keep the compatibility bundle available.
func (c Config) LegacyEntryUnused(legacy string) (bool, error) {
	for _, name := range migrationFiles {
		data, _, _, err := read(filepath.Join(c.Home, filepath.FromSlash(name)))
		if err != nil {
			return false, err
		}
		if bytes.Contains(data, []byte(legacyApp)) || bytes.Contains(data, []byte(legacy)) {
			return false, nil
		}
	}
	return true, nil
}

func (c Config) MigrationPreview() ([]Change, error) {
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(c.Executable)))
	oldSibling := filepath.Join(filepath.Dir(bundle), legacyApp, "Contents", "MacOS", "ohssh")
	legacy := func(path string) bool { return path == legacyExecutable || path == oldSibling }
	var result []Change
	for i, name := range migrationFiles {
		path := filepath.Join(c.Home, filepath.FromSlash(name))
		before, mode, exists, err := read(path)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		var after []byte
		if i == 2 {
			after, err = migrateNotify(before, c.Executable, legacy)
		} else {
			after, err = migrateJSONHooks(before, func(command string) string {
				return migrateHookCommand(command, c.Executable, legacy)
			})
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if !bytes.Equal(before, after) {
			result = append(result, Change{Path: path, Before: before, After: after, existed: true, mode: mode})
		}
	}
	return result, nil
}

func migrateHookCommand(command, executable string, legacy func(string) bool) string {
	start := len(command) - len(strings.TrimLeft(command, " \t"))
	if start == len(command) {
		return command
	}
	word := command[start:]
	end := strings.IndexAny(word, " \t\r\n")
	program := ""
	if word[0] == '\'' || word[0] == '"' {
		end = strings.IndexByte(word[1:], word[0]) + 2
		if end == 1 {
			return command
		}
		program = word[1 : end-1]
	} else if end > 0 {
		program = word[:end]
	}
	if end <= 0 || !legacy(program) {
		return command
	}
	args := strings.Fields(word[end:])
	if len(args) < 2 || args[0] != "notify" {
		return command
	}
	quoted := "'" + strings.ReplaceAll(executable, "'", "'\\''") + "'"
	return command[:start] + quoted + word[end:]
}

func migrateJSONHooks(data []byte, update func(string) string) ([]byte, error) {
	if !json.Valid(data) {
		return nil, fmt.Errorf("invalid hook JSON")
	}
	at, ok, err := objectField(data, "hooks", false)
	if err != nil || !ok {
		return data, err
	}
	block := data[at.first:at.last]
	var events map[string]json.RawMessage
	if err := json.Unmarshal(block, &events); err != nil {
		return nil, err
	}
	for event := range events {
		groups, _, err := objectField(block, event, false)
		if err != nil {
			return nil, err
		}
		next, err := editHookArray(block[groups.first:groups.last], func(group []byte) ([]byte, error) {
			hooks, ok, err := objectField(group, "hooks", false)
			if err != nil || !ok {
				return group, err
			}
			next, err := editHookArray(group[hooks.first:hooks.last], func(hook []byte) ([]byte, error) {
				command, ok, err := objectField(hook, "command", false)
				if err != nil || !ok {
					return hook, err
				}
				var before string
				if err := json.Unmarshal(hook[command.first:command.last], &before); err != nil {
					return nil, err
				}
				if after := update(before); after != before {
					return replace(hook, command, jsonString(after)), nil
				}
				return hook, nil
			})
			return replace(group, hooks, next), err
		})
		if err != nil {
			return nil, err
		}
		block = replace(block, groups, next)
	}
	return replace(data, at, block), nil
}

func editHookArray(data []byte, edit func([]byte) ([]byte, error)) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	token, err := dec.Token()
	if err != nil || token != json.Delim('[') {
		return nil, fmt.Errorf("expected hooks array")
	}
	var result []byte
	var offset int
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		end := int(dec.InputOffset())
		next, err := edit(raw)
		if err != nil {
			return nil, err
		}
		result = append(result, data[offset:end-len(raw)]...)
		result = append(result, next...)
		offset = end
	}
	return append(result, data[offset:]...), nil
}

func migrateNotify(data []byte, executable string, legacy func(string) bool) ([]byte, error) {
	before, err := codexNotify(data)
	if err != nil || len(before) == 0 || !legacy(before[0]) || !managedNotify(before, before[0]) {
		return data, err
	}
	var parser unstable.Parser
	parser.Reset(data)
	for parser.NextExpression() {
		expr := parser.Expression()
		if expr.Kind == unstable.Table || expr.Kind == unstable.ArrayTable {
			break
		}
		if expr.Kind != unstable.KeyValue {
			continue
		}
		key := expr.Key()
		if !key.Next() || string(key.Node().Data) != "notify" || !key.IsLast() {
			continue
		}
		node := expr.Value().Child()
		if node == nil || node.Kind != unstable.String {
			break
		}
		return replace(data, span{int(node.Raw.Offset), int(node.Raw.Offset + node.Raw.Length)}, jsonString(executable)), nil
	}
	return nil, fmt.Errorf("unable to locate Codex notify entry")
}
