package hookconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

type span struct{ first, last int }

func replace(data []byte, at span, newBytes []byte) []byte {
	result := make([]byte, 0, len(data)-(at.last-at.first)+len(newBytes))
	result = append(result, data[:at.first]...)
	result = append(result, newBytes...)
	return append(result, data[at.last:]...)
}

func objectField(data []byte, name string, aliases bool) (span, bool, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return span{}, false, errors.New("expected JSON object")
	}
	var found span
	ok := false
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return span{}, false, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return span{}, false, err
		}
		end := int(dec.InputOffset())
		keyText := key.(string)
		if keyText == name || (aliases && normalized(keyText) == normalized(name)) {
			if ok {
				return span{}, false, errors.New("duplicate hook event")
			}
			found, ok = span{end - len(value), end}, true
		}
	}
	return found, ok, nil
}

func normalized(name string) string { return strings.ReplaceAll(strings.ToLower(name), "_", "") }

func addField(data []byte, name string, value []byte) []byte {
	end := bytes.LastIndexByte(data, '}')
	field := append(jsonString(name), ':')
	field = append(field, value...)
	if len(bytes.TrimSpace(data[bytes.IndexByte(data, '{')+1:end])) > 0 {
		field = append([]byte{','}, field...)
	}
	return replace(data, span{end, end}, field)
}

func editJSON(data []byte, events []string, command string, remove, aliases bool) ([]byte, error) {
	original := data
	if len(data) == 0 && remove {
		return data, nil
	}
	if len(data) == 0 {
		data = []byte("{\n  \"hooks\": {}\n}\n")
	}
	if !json.Valid(data) {
		return nil, errors.New("invalid hook JSON")
	}
	if _, ok, err := objectField(data, "hooks", false); err != nil {
		return nil, err
	} else if !ok {
		if remove {
			return data, nil
		}
		data = addField(data, "hooks", []byte("{}"))
	}
	for _, event := range events {
		var matcher string
		if !aliases && (event == "PreToolUse" || event == "PostToolUse") {
			matcher = "AskUserQuestion"
		}
		group, _ := json.Marshal(struct {
			Matcher string              `json:"matcher,omitempty"`
			Hooks   []map[string]string `json:"hooks"`
		}{Matcher: matcher, Hooks: []map[string]string{{"type": "command", "command": command}}})
		fields, _, _ := objectField(data, "hooks", false)
		block := data[fields.first:fields.last]
		hook, ok, err := objectField(block, event, aliases)
		if err != nil {
			return nil, err
		}
		if !ok {
			if !remove {
				block = addField(block, event, append(append([]byte{'['}, group...), ']'))
			}
		} else {
			next, err := editGroups(block[hook.first:hook.last], group, command, matcher, remove)
			if err != nil {
				return nil, err
			}
			block = replace(block, hook, next)
		}
		data = replace(data, fields, block)
	}
	if bytes.Equal(original, data) {
		return data, nil
	}
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, bytes.TrimSpace(data), "", "  "); err != nil {
		return nil, err
	}
	formatted.WriteByte('\n')
	return formatted.Bytes(), nil
}

func editGroups(data, group []byte, command, matcher string, remove bool) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	token, err := dec.Token()
	if err != nil || token != json.Delim('[') {
		return nil, errors.New("expected hooks array")
	}
	count := 0
	previousEnd := 0
	for dec.More() {
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		end := int(dec.InputOffset())
		var entry struct {
			Matcher string
			Hooks   []struct{ Type, Command string }
		}
		if json.Unmarshal(value, &entry) == nil && entry.Matcher == matcher && len(entry.Hooks) == 1 &&
			entry.Hooks[0].Type == "command" && entry.Hooks[0].Command == command {
			if !remove {
				return data, nil
			}
			from := end - len(value)
			to := end
			if previousEnd > 0 {
				from = previousEnd
			} else if dec.More() {
				offset := bytes.IndexByte(data[end:], ',')
				to = end + offset + 1
			}
			return replace(data, span{from, to}, nil), nil
		}
		previousEnd = end
		count++
	}
	if remove {
		return data, nil
	}
	end := bytes.LastIndexByte(data, ']')
	if count > 0 {
		group = append([]byte{','}, group...)
	}
	return replace(data, span{end, end}, group), nil
}

func jsonString(s string) []byte { b, _ := json.Marshal(s); return b }
