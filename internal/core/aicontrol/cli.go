package aicontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func RunCLI(ctx context.Context, args []string, out, stderr io.Writer, backend Backend) int {
	asJSON := slices.Contains(args, "--json")
	args = slices.DeleteFunc(slices.Clone(args), func(s string) bool { return s == "--json" })
	fail := func(code, message string) int {
		if asJSON {
			_ = json.NewEncoder(out).Encode(map[string]string{"code": code, "error": message})
		} else {
			fmt.Fprintln(stderr, message)
		}
		return 1
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(out, "Usage: ohtty ctl <tool> [--parameter value] [--json]")
		for _, t := range tools {
			fmt.Fprintf(out, "  %-14s %s\n", t.Name, t.Description)
		}
		return 0
	}
	name := args[0]
	switch name {
	case "list":
		name = "list_sessions"
	case "run":
		name = "run_command"
	}
	index := slices.IndexFunc(tools, func(t tool) bool { return t.Name == name })
	if index < 0 {
		return fail("unknown_tool", "unknown tool: "+name)
	}
	params, err := cliParameters(tools[index], args[1:])
	if err != nil {
		return fail("invalid_arguments", err.Error())
	}
	data, err := json.Marshal(params)
	if err != nil {
		return fail("invalid_arguments", err.Error())
	}
	reply, err := backend.Call(ctx, ipc.AICall{Method: "tool", Tool: name, Args: data})
	if err != nil {
		return fail("ipc", err.Error())
	}
	if reply.Code != "" {
		if asJSON && len(reply.Data) != 0 {
			_ = json.NewEncoder(out).Encode(struct {
				Code  string          `json:"code"`
				Error string          `json:"error"`
				Data  json.RawMessage `json:"data"`
			}{reply.Code, reply.Message, reply.Data})
			return 1
		}
		return fail(reply.Code, reply.Message)
	}
	if asJSON {
		fmt.Fprintln(out, string(reply.Data))
		return 0
	}
	if name == "read_terminal" {
		var result struct{ Text string }
		if json.Unmarshal(reply.Data, &result) == nil {
			fmt.Fprintln(out, result.Text)
			return 0
		}
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, reply.Data, "", "  ") == nil {
		fmt.Fprintln(out, pretty.String())
	} else {
		fmt.Fprintln(out, strings.TrimSpace(string(reply.Data)))
	}
	return 0
}
