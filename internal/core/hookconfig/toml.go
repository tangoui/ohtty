package hookconfig

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/pelletier/go-toml/v2/unstable"
)

func editNotify(data []byte, program string, undo bool) ([]byte, error) {
	current, err := codexNotify(data)
	if err != nil {
		return nil, err
	}
	managed := managedNotify(current, program)
	var argv []string
	switch {
	case undo && !managed, !undo && managed:
		return data, nil
	case undo && current[1] == "notify-chain":
		argv = current[2:]
	case undo:
	case len(current) > 0:
		argv = append([]string{program, "notify-chain"}, current...)
	default:
		argv = []string{program, "notify", "codex"}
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
		keySpan := key.Node().Raw
		start := int(keySpan.Offset + keySpan.Length)
		start += bytes.IndexByte(data[start:], '[')
		end := start + 1
		for child := expr.Value().Child(); child != nil; child = child.Next() {
			if child.Kind == unstable.String && int(child.Raw.Offset+child.Raw.Length) > end {
				end = int(child.Raw.Offset + child.Raw.Length)
			}
		}
		for end < len(data) && data[end] != ']' {
			if data[end] == '#' {
				if n := bytes.IndexByte(data[end:], '\n'); n >= 0 {
					end += n
				}
			}
			end++
		}
		if start < 0 || end >= len(data) {
			return nil, errors.New("unable to locate existing Codex notify")
		}
		if undo && len(argv) == 0 {
			prefix := bytes.LastIndexByte(data[:int(keySpan.Offset)], '\n') + 1
			end++
			if end < len(data) && data[end] == '\n' {
				end++
			}
			return replace(data, span{prefix, end}, nil), nil
		}
		return replace(data, span{start, end + 1}, tomlArgv(argv)), nil
	}
	if len(current) > 0 {
		return nil, errors.New("unable to locate existing Codex notify")
	}
	return append(append([]byte("notify = "), tomlArgv(argv)...), append([]byte("\n"), data...)...), nil
}

func tomlArgv(argv []string) []byte {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, val := range argv {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s", jsonString(val))
	}
	b.WriteByte(']')
	return b.Bytes()
}
