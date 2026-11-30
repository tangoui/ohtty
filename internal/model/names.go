package model

import (
	"fmt"
	"path/filepath"
	"strings"
)

func DefaultSessionName(dir string, command Command, sessions []Session) string {
	base := filepath.Base(filepath.Clean(dir))
	if command.Kind == Claude || command.Kind == Codex {
		base += " · " + string(command.Kind)
	}
	if command.Kind == Custom {
		if word := strings.Fields(command.Text); len(word) > 0 {
			base += " · " + SafeSummary(filepath.Base(word[0]))
		}
	}
	if base == "." || base == "" {
		base = "本机会话"
	}
	taken := make(map[string]bool, len(sessions))
	for _, session := range sessions {
		taken[session.Name] = true
	}
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s %d", base, i)
		if !taken[candidate] {
			return candidate
		}
	}
}
