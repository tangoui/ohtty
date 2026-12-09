package aicontrol

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type field struct {
	Type        string   `json:"type,omitempty"`
	Description string   `json:"description"`
	Minimum     int      `json:"minimum,omitempty"`
	Maximum     int      `json:"maximum,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Items       *field   `json:"items,omitempty"`
}

type inputSchema struct {
	Type                 string           `json:"type"`
	Properties           map[string]field `json:"properties"`
	Required             []string         `json:"required,omitempty"`
	AdditionalProperties bool             `json:"additionalProperties"`
}

type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Input       inputSchema     `json:"inputSchema"`
	Annotations map[string]bool `json:"annotations,omitempty"`
}

func readTool(name, description string, fields map[string]field, required ...string) tool {
	return tool{Name: name, Description: description, Input: inputSchema{Type: "object", Properties: fields, Required: required},
		Annotations: map[string]bool{"readOnlyHint": true}}
}

var paneField = field{Type: "string", Description: "Terminal pane ID. Defaults to your own pane inside ohtty."}
var sessionField = field{Type: "string", Description: "Session ID."}
var tabField = field{Type: "string", Description: "Tab ID."}
var stringField = field{Type: "string"}
var commandField = field{Type: "string", Description: "A single line of shell input."}
var timeoutField = field{Type: "integer", Minimum: 1, Maximum: 600000}

func writeTool(name, description string, fields map[string]field, required ...string) tool {
	return tool{Name: name, Description: description, Input: inputSchema{Type: "object", Properties: fields, Required: required},
		Annotations: map[string]bool{"readOnlyHint": false, "destructiveHint": name == "close" || name == "run_command" || name == "send_keys"}}
}

var tools = []tool{
	readTool("list_sessions", "List ohtty groups, sessions, tabs and panes with their current status.", map[string]field{"session": sessionField}),
	readTool("read_terminal", "Read plain text from an ohtty terminal.", map[string]field{
		"pane":          paneField,
		"lines":         {Type: "integer", Minimum: 1, Maximum: 2000, Description: "Maximum rows to read. Defaults to 400."},
		"after_command": {Type: "string", Description: "A command ID or exact command line whose output is requested."},
	}),
	readTool("get_attention", "List ohtty sessions waiting for attention.", map[string]field{"session": sessionField}),
	readTool("git_status", "Read Git branch, changed files and diff statistics in an ohtty workspace.", map[string]field{"session": sessionField, "pane": paneField}),
	readTool("wait_for", "Wait for text, command exit, or an idle shell in an ohtty terminal.", map[string]field{
		"pane":       paneField,
		"until":      {Type: "string", Enum: []string{"text", "exit", "idle"}, Description: "Condition to wait for."},
		"text":       {Type: "string", Description: "Text to match when waiting for text."},
		"command_id": {Type: "integer", Minimum: 1, Description: "Specific command ID when waiting for exit."},
		"timeout_ms": {Type: "integer", Minimum: 1, Maximum: 600000, Description: "Maximum wait in milliseconds. Defaults to 30000."},
	}, "until"),
	writeTool("open_tab", "Open a shell, agent, Files, or Git tab.", map[string]field{
		"session": sessionField, "pane": paneField,
		"kind":  {Type: "string", Enum: []string{"shell", "agent", "files", "git"}},
		"agent": stringField, "directory": stringField, "command": commandField,
	}),
	writeTool("split_pane", "Split an existing pane.", map[string]field{
		"pane":      paneField,
		"kind":      {Type: "string", Enum: []string{"shell", "agent", "files", "git"}},
		"direction": {Type: "string", Enum: []string{"right", "down", "left", "up"}},
		"agent":     stringField, "directory": stringField, "command": commandField,
	}),
	writeTool("run_command", "Submit one command at a clean shell prompt and wait for its result.", map[string]field{
		"pane": paneField, "command": commandField, "timeout_ms": timeoutField,
	}, "command"),
	writeTool("send_keys", "Queue printable text or a list of named terminal keys.", map[string]field{
		"pane": paneField, "text": stringField, "keys": {Type: "array", Items: &stringField},
	}),
	writeTool("focus", "Navigate the desktop to a session, tab, or pane.", map[string]field{
		"session": sessionField, "tab": tabField, "pane": paneField,
	}),
	writeTool("notify_user", "Send an ohtty attention notification.", map[string]field{
		"session": sessionField, "pane": paneField, "message": stringField,
	}, "message"),
	writeTool("create_session", "Create a session containing a shell or a supported terminal agent.", map[string]field{
		"directory": stringField, "name": stringField, "agent": stringField,
	}, "directory"),
	writeTool("rename", "Rename a session or tab.", map[string]field{
		"session": sessionField, "tab": tabField, "name": stringField,
	}, "name"),
	writeTool("close", "Request confirmation to close one session, tab, or pane.", map[string]field{
		"session": sessionField, "tab": tabField, "pane": paneField,
	}),
}

func cliParameters(t tool, args []string) (map[string]any, error) {
	result := make(map[string]any)
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		name, inline, hasInline := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		name = strings.ReplaceAll(name, "-", "_")
		field, ok := t.Input.Properties[name]
		if !ok || !strings.HasPrefix(arg, "--") {
			return nil, fmt.Errorf("unknown argument %q", arg)
		}
		if _, duplicate := result[name]; duplicate {
			return nil, fmt.Errorf("duplicate argument %s", arg)
		}
		value := inline
		if !hasInline {
			if len(args) == 0 || strings.HasPrefix(args[0], "--") {
				return nil, fmt.Errorf("%s needs a value", arg)
			}
			value, args = args[0], args[1:]
		}
		switch field.Type {
		case "integer":
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%s needs an integer", arg)
			}
			result[name] = n
		case "array":
			var values []string
			if err := json.Unmarshal([]byte(value), &values); err != nil || values == nil {
				return nil, fmt.Errorf("%s needs a JSON array of strings", arg)
			}
			result[name] = values
		default:
			result[name] = value
		}
	}
	return result, nil
}
