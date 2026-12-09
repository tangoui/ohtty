package model

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

// DevelopmentCommand recognizes package-manager dev tasks without displaying arbitrary arguments.
func DevelopmentCommand(line string) string {
	words := strings.Fields(line)
	if len(words) < 2 {
		return ""
	}
	manager := filepath.Base(words[0])
	switch manager {
	case "pnpm", "npm", "yarn", "bun":
		if words[1] == "dev" || len(words) > 2 && words[1] == "run" && words[2] == "dev" {
			return manager + " dev"
		}
	}
	return ""
}

func DefaultSessionName(dir string, command Command, sessions []Session) string {
	dir = filepath.Clean(dir)
	base := filepath.Base(dir)
	if userDir, err := os.UserHomeDir(); err == nil && userDir != "" && dir == filepath.Clean(userDir) {
		base = "~"
	}
	if command.Kind == Claude || command.Kind == Codex {
		base += " · " + string(command.Kind)
	}
	if command.Kind == Custom {
		if word := strings.Fields(command.Text); len(word) > 0 {
			base += " · " + SafeSummary(filepath.Base(word[0]))
		}
	}
	if base == "." || base == "" {
		base = i18n.T(i18n.Chinese, "backend.localSessionName")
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
