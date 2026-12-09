package agent

import (
	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

type LaunchOptions struct{ Directory, Model, Effort string }
type LaunchSpec struct {
	Path, Directory string
	Args, Env       []string
}

func TerminalLaunch(instance Instance, options LaunchOptions) (LaunchSpec, error) {
	descriptor, ok := Lookup(instance.AgentID)
	if !ok || !(filepath.IsAbs(instance.Path) || path.IsAbs(instance.Path)) || !(filepath.IsAbs(options.Directory) || path.IsAbs(options.Directory)) {
		return LaunchSpec{}, i18n.NewError("backend.agentCLIOrDirUnavailable")
	}
	if len(options.Model) > 128 || len(options.Effort) > 32 || strings.ContainsAny(options.Model+options.Effort, "\x00\r\n") {
		return LaunchSpec{}, i18n.NewError("backend.agentModelEffortInvalid")
	}
	spec := LaunchSpec{Path: instance.Path, Directory: options.Directory, Args: []string{instance.Path}, Env: envscrub.Environ()}
	if instance.SearchPath != "" {
		spec.Env = append(spec.Env, "PATH="+instance.SearchPath)
	}
	switch descriptor.ID {
	case "claude-agent-teams":
		spec.Env = append(spec.Env, "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1")
	case "opencode2":
		spec.Args = append(spec.Args, "--standalone")
	case "goose":
		spec.Args = append(spec.Args, "session")
	case "kiro":
		spec.Args = append(spec.Args, "chat", "--tui")
	case "rovo":
		spec.Args = append(spec.Args, "rovodev", "run")
	case "hermes":
		spec.Args = append(spec.Args, "--tui")
	case "dsh":
		spec.Args = append(spec.Args, ".")
	}
	switch descriptor.ID {
	case "claude", "claude-agent-teams", "codex":
		if options.Model != "" {
			spec.Args = append(spec.Args, "--model", options.Model)
		}
		if options.Effort != "" {
			if descriptor.ID == "codex" {
				if !slices.Contains([]string{"minimal", "low", "medium", "high", "xhigh"}, options.Effort) {
					return LaunchSpec{}, i18n.NewError("backend.codexEffortInvalid")
				}
				spec.Args = append(spec.Args, "-c", `model_reasoning_effort="`+options.Effort+`"`)
			} else {
				if !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, options.Effort) {
					return LaunchSpec{}, i18n.NewError("backend.claudeEffortInvalid")
				}
				spec.Args = append(spec.Args, "--effort", options.Effort)
			}
		}
	default:
		if options.Model != "" || options.Effort != "" {
			return LaunchSpec{}, i18n.NewError("backend.agentUsesDefaultModel")
		}
	}
	return spec, nil
}
