package agent

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

type toolArguments struct {
	Cmd      string
	Command  string
	FilePath string `json:"file_path"`
}

var embeddedCommand = regexp.MustCompile("\\bcmd\\s*:\\s*(\"(?:[^\"\\\\]|\\\\.)*\")")
var textExitCode = regexp.MustCompile("(?im)^(?:Process exited with code|Exit code:)\\s*(-?\\d+)\\b")

type toolResult struct {
	Output, Stdout, Stderr string
	ChunkID                string `json:"chunk_id"`
	ExitCode               *int   `json:"exit_code"`
	ExitCodeCamel          *int   `json:"exitCode"`
}

func (r toolResult) code() *int {
	if r.ExitCode != nil {
		return r.ExitCode
	}
	return r.ExitCodeCamel
}

func ToolCallLabel(name string, raw json.RawMessage) string {
	var arguments string
	if json.Unmarshal(raw, &arguments) == nil {
		raw = json.RawMessage(arguments)
	}
	var details toolArguments
	if json.Unmarshal(raw, &details) == nil {
		if details.Cmd != "" {
			return details.Cmd
		}
		if details.Command != "" {
			return details.Command
		}
		if details.FilePath != "" {
			return name + " " + details.FilePath
		}
	}
	if name == "exec" {
		if match := embeddedCommand.FindSubmatch(raw); match != nil {
			if command, err := strconv.Unquote(string(match[1])); err == nil {
				return command
			}
		}
		if body := strings.TrimSpace(string(raw)); body != "" && body != "null" {
			return body
		}
	}
	return name
}

func ToolOutput(raw json.RawMessage) (string, *int) {
	var text string
	var code *int
	if json.Unmarshal(raw, &text) != nil {
		var parts []struct{ Type, Text string }
		if json.Unmarshal(raw, &parts) == nil {
			var lines []string
			for _, part := range parts {
				if part.Type == "text" || part.Type == "input_text" || part.Type == "output_text" {
					lines = append(lines, part.Text)
				}
			}
			text = strings.Join(lines, "\n")
		} else {
			var value toolResult
			if json.Unmarshal(raw, &value) == nil {
				text = strings.TrimSpace(strings.Join([]string{value.Output, value.Stdout, value.Stderr}, "\n"))
				code = value.code()
			}
		}
	}
	if strings.HasPrefix(text, "Script completed\n") {
		if _, output, ok := strings.Cut(text, "\nOutput:\n"); ok {
			var result toolResult
			if json.Unmarshal([]byte(strings.TrimSpace(output)), &result) == nil &&
				result.ChunkID != "" && result.code() != nil {
				text, code = result.Output, result.code()
			}
		}
	}
	if code == nil {
		if match := textExitCode.FindStringSubmatch(text); match != nil {
			if parsed, err := strconv.Atoi(match[1]); err == nil {
				code = &parsed
			}
		}
	}
	text = strings.TrimSpace(text)
	const maxBytes = 4096
	if len(text) > maxBytes {
		text = strings.ToValidUTF8(text[:maxBytes], "�") + "\n…"
	}
	return text, code
}
