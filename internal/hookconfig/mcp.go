package hookconfig

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

type MCPClient string

const (
	MCPClaude MCPClient = "claude"
	MCPCodex  MCPClient = "codex"
)

const mcpManagedKey = "OHTTY_MCP_MANAGED"

type MCPConfig struct {
	Config
	ClaudeDir, CodexDir, DataDir string
}

type MCPPreview struct {
	ID     string
	change Change
	config MCPConfig
	client MCPClient
}

// Change returns a copy of the file change for rendering a preview.
func (p MCPPreview) Change() Change {
	change := p.change
	change.Before, change.After = bytes.Clone(change.Before), bytes.Clone(change.After)
	return change
}

type MCPStatus struct {
	Path, Entry string
}

// Status returns only the configured ohtty entry. Unrelated client settings
// stay out of the settings preview.
func (c MCPConfig) Status(client MCPClient) (MCPStatus, error) {
	path, err := c.path(client)
	if err != nil {
		return MCPStatus{}, err
	}
	status := MCPStatus{Path: path}
	data, _, exists, err := read(path)
	if err != nil || !exists {
		return status, err
	}
	if client == MCPClaude {
		edited, err := editClaudeMCP(data, c.entry(client), true)
		if err != nil || bytes.Equal(data, edited) {
			return status, err
		}
		section, _, err := objectField(data, "mcpServers", false)
		if err != nil {
			return status, err
		}
		object := data[section.first:section.last]
		item, _, err := objectField(object, "ohtty", false)
		if err != nil {
			return status, err
		}
		var formatted bytes.Buffer
		if err := json.Indent(&formatted, object[item.first:item.last], "", "  "); err != nil {
			return status, err
		}
		status.Entry = formatted.String()
		return status, nil
	}
	edited, err := editCodexMCP(data, c.entry(client), true)
	if err != nil || bytes.Equal(data, edited) {
		return status, err
	}
	first := 0
	for first < len(edited) && data[first] == edited[first] {
		first++
	}
	status.Entry = string(bytes.TrimSpace(data[first : first+len(data)-len(edited)]))
	return status, nil
}

type mcpEntry struct {
	Type    string            `json:"type,omitempty" toml:"type,omitempty"`
	Command string            `json:"command" toml:"command"`
	Args    []string          `json:"args" toml:"args"`
	Env     map[string]string `json:"env" toml:"env"`
}

func (c MCPConfig) path(client MCPClient) (string, error) {
	switch client {
	case MCPClaude:
		dir := c.ClaudeDir
		if dir == "" {
			dir = c.Home
		}
		if filepath.IsAbs(dir) {
			return filepath.Join(dir, ".claude.json"), nil
		}
	case MCPCodex:
		dir := c.CodexDir
		if dir == "" && filepath.IsAbs(c.Home) {
			dir = filepath.Join(c.Home, ".codex")
		}
		if filepath.IsAbs(dir) {
			return filepath.Join(dir, "config.toml"), nil
		}
	}
	return "", errors.New("invalid MCP client configuration directory")
}

func (c MCPConfig) entry(client MCPClient) mcpEntry {
	entry := mcpEntry{Command: c.Executable, Args: []string{"mcp"}, Env: map[string]string{mcpManagedKey: "1"}}
	if client == MCPClaude {
		entry.Type = "stdio"
	}
	if c.DataDir != "" {
		entry.Args = append(entry.Args, "--data-dir", c.DataDir)
	}
	return entry
}

func (c MCPConfig) Preview(client MCPClient, remove bool) (MCPPreview, error) {
	path, err := c.path(client)
	if err != nil {
		return MCPPreview{}, err
	}
	if !filepath.IsAbs(c.Executable) || !filepath.IsAbs(c.Root) || c.DataDir != "" && !filepath.IsAbs(c.DataDir) {
		return MCPPreview{}, errors.New("invalid MCP executable or profile directory")
	}
	before, mode, exists, err := read(path)
	if err != nil {
		return MCPPreview{}, err
	}
	entry := c.entry(client)
	var after []byte
	if client == MCPClaude {
		after, err = editClaudeMCP(before, entry, remove)
	} else {
		after, err = editCodexMCP(before, entry, remove)
	}
	if err != nil {
		return MCPPreview{}, fmt.Errorf("%s: %w", path, err)
	}
	if bytes.Equal(before, after) {
		return MCPPreview{}, nil
	}
	change := Change{Path: path, Before: before, After: after, existed: exists, mode: mode}
	return MCPPreview{ID: rand.Text(), change: change, config: c, client: client}, nil
}

func (c MCPConfig) Apply(preview MCPPreview, id string) error {
	path, err := c.path(preview.client)
	if err != nil || id == "" || preview.ID != id || c != preview.config || path != preview.change.Path {
		return errors.New("MCP configuration preview has expired")
	}
	return c.Config.apply([]Change{preview.change}, nil)
}

func (e mcpEntry) managed(client MCPClient) bool {
	typeOK := client == MCPClaude && e.Type == "stdio" || client == MCPCodex && e.Type == ""
	argsOK := slices.Equal(e.Args, []string{"mcp"}) ||
		len(e.Args) == 3 && e.Args[0] == "mcp" && e.Args[1] == "--data-dir" && filepath.IsAbs(e.Args[2])
	return typeOK && argsOK && filepath.IsAbs(e.Command) && len(e.Env) == 1 && e.Env[mcpManagedKey] == "1"
}

var mcpConflict = errors.New("the existing ohtty MCP entry is managed by the client configuration")

func editClaudeMCP(data []byte, entry mcpEntry, remove bool) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		if remove {
			return data, nil
		}
		data = []byte("{}\n")
	}
	if !json.Valid(data) {
		return nil, errors.New("invalid Claude Code JSON")
	}
	section, exists, err := objectField(data, "mcpServers", false)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	if !exists {
		if remove {
			return data, nil
		}
		return addField(data, "mcpServers", addField([]byte("{}"), "ohtty", encoded)), nil
	}
	object := data[section.first:section.last]
	server, exists, err := objectField(object, "ohtty", false)
	if err != nil {
		return nil, err
	}
	var edited []byte
	if exists {
		var original mcpEntry
		decoder := json.NewDecoder(bytes.NewReader(object[server.first:server.last]))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&original) != nil || !original.managed(MCPClaude) {
			return nil, mcpConflict
		}
		if remove {
			edited, err = removeJSONObjectField(object, "ohtty")
			if err != nil {
				return nil, err
			}
		} else if reflect.DeepEqual(entry, original) {
			return data, nil
		} else {
			edited = replace(object, server, encoded)
		}
	} else if remove {
		return data, nil
	} else {
		edited = addField(object, "ohtty", encoded)
	}
	return replace(data, section, edited), nil
}

func removeJSONObjectField(data []byte, name string) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	for decoder.More() {
		start := int(decoder.InputOffset())
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if key != name {
			continue
		}
		end := int(decoder.InputOffset())
		item := bytes.TrimLeft(data[start:end], " \r\n\t")
		start = end - len(item)
		if item[0] != ',' {
			if tail := bytes.TrimLeft(data[end:], " \r\n\t"); bytes.HasPrefix(tail, []byte(",")) {
				end = len(data) - len(tail) + 1
			}
		}
		return replace(data, span{start, end}, nil), nil
	}
	return data, nil
}

func codexMCPBlock(entry mcpEntry) []byte {
	return fmt.Appendf(nil, "\n# Managed by ohtty\n[mcp_servers.ohtty]\ncommand = %s\nargs = %s\nenv = { %s = \"1\" }\n",
		jsonString(entry.Command), tomlArgv(entry.Args), mcpManagedKey)
}

func editCodexMCP(data []byte, entry mcpEntry, remove bool) ([]byte, error) {
	var table map[string]any
	if err := toml.Unmarshal(data, &table); err != nil {
		return nil, err
	}
	servers, _ := table["mcp_servers"].(map[string]any)
	if raw, exists := servers["ohtty"]; exists {
		existing, ok := raw.(map[string]any)
		if !ok || len(existing) != 3 {
			return nil, mcpConflict
		}
		// Decode the table independently so a user-defined sibling remains untouched.
		encoded, err := toml.Marshal(existing)
		if err != nil {
			return nil, err
		}
		var original mcpEntry
		if toml.Unmarshal(encoded, &original) != nil || !original.managed(MCPCodex) {
			return nil, mcpConflict
		}
		block := codexMCPBlock(original)
		first := codexMCPBlockOffset(data, block)
		if first < 0 {
			return nil, mcpConflict
		}
		var next []byte
		if !remove {
			next = codexMCPBlock(entry)
		}
		return replace(data, span{first, first + len(block)}, next), nil
	}
	if remove {
		return data, nil
	}
	if _, exists := table["mcp_servers"]; exists && servers == nil {
		return nil, errors.New("Codex mcp_servers is not a table")
	}
	block := codexMCPBlock(entry)
	result := append(bytes.Clone(data), block...)
	if err := toml.Unmarshal(result, &table); err != nil {
		return nil, fmt.Errorf("cannot append an ohtty MCP table: %w", err)
	}
	return result, nil
}

func codexMCPBlockOffset(data, block []byte) int {
	var parser unstable.Parser
	parser.Reset(data)
	for parser.NextExpression() {
		statement := parser.Expression()
		if statement.Kind != unstable.Table {
			continue
		}
		keys := statement.Key()
		if !keys.Next() || string(keys.Node().Data) != "mcp_servers" {
			continue
		}
		offset := int(keys.Node().Raw.Offset)
		if !keys.Next() || string(keys.Node().Data) != "ohtty" || !keys.IsLast() {
			continue
		}
		const prefix = "\n# Managed by ohtty\n["
		start := offset - len(prefix)
		if start >= 0 && bytes.HasPrefix(data[start:], block) {
			return start
		}
		return -1
	}
	return -1
}
