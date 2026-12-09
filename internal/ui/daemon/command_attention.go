package daemon

import (
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui/terminal/vt"
)

type commandTracker struct {
	line    string
	started time.Time
	agent   model.CommandKind
}

func (t *commandTracker) observe(e vt.Event, at time.Time, settings model.NotificationSettings) model.AttentionEvent {
	switch e.Kind {
	case vt.EventCommandLine:
		t.line = e.CommandLine
	case vt.EventCommandStart:
		if t.started.IsZero() {
			t.started = at
			t.agent = commandAgent(t.line)
		}
	case vt.EventCommandEnd:
		start, line, agent := t.started, t.line, t.agent
		*t = commandTracker{}
		if start.IsZero() || !e.HasExitCode || agent == model.Claude || agent == model.Codex || at.Sub(start) < settings.Threshold(e.ExitCode) {
			break
		}
		result := model.AttentionEvent{Reason: model.Done, Source: "shell", At: at, ExitCode: e.ExitCode, Summary: line, Duration: at.Sub(start)}
		if e.ExitCode != 0 {
			result.Reason = model.Failure
			result.Summary = line + i18n.T(i18n.Chinese, "backend.commandExitSuffix", "code", e.ExitCode)
		}
		return result
	}
	return model.AttentionEvent{}
}

func commandAgent(line string) model.CommandKind {
	name := commandProgram(line)
	for _, suffix := range []string{".exe", ".cmd", ".bat"} {
		name = strings.TrimSuffix(name, suffix)
	}
	return model.CommandKind(agent.DetectProgram(name))
}

func commandProgram(line string) string {
	fields := strings.Fields(line)
	for _, field := range fields {
		switch field {
		case "exec", "env", "command", "nohup", "time":
			continue
		}
		if strings.Contains(field, "=") {
			continue
		}
		base := field[strings.LastIndexAny(field, "/\\")+1:]
		base = strings.Trim(base, "\"';&|")
		return model.SafeSummary(base)
	}
	return ""
}

var approvalPatterns = []string{
	"Would you like to run the following command?",
	"Would you like to grant these permissions?",
	"Would you like to make the following edits?",
	"Would you like to send input to the existing terminal?",
	"Do you want to approve network access to",
}

func approvalScreen(screen string, patterns []string) bool {
	if len(patterns) == 0 {
		patterns = approvalPatterns
	}
	lines := strings.Split(screen, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		for _, p := range patterns {
			if p == "" || !strings.HasPrefix(line, p) {
				continue
			}
			choices := strings.Join(lines[i:min(i+14, len(lines))], "\n")
			if strings.Contains(choices, "1.") && (strings.Contains(choices, "2.") || strings.Contains(choices, "esc")) {
				return true
			}
		}
	}
	return false
}
