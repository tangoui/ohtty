package agent

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/i18n"
)

type ToolDataPath struct {
	Key, Path, Label string
}

func toolDataNames(id ID) (string, []struct{ key, name, label string }) {
	switch id {
	case "codex":
		return ".codex", []struct{ key, name, label string }{
			{"config", "config.toml", "backend.toolDataConfig"},
			{"sessions", "sessions", "backend.toolDataSessions"},
			{"archive", "archived_sessions", "backend.toolDataArchive"},
		}
	case "claude":
		return ".claude", []struct{ key, name, label string }{
			{"config", "settings.json", "backend.toolDataConfig"},
			{"history", "history.jsonl", "backend.toolDataHistory"},
		}
	default:
		return "", nil
	}
}

func ToolDataPaths(id ID, home string) []ToolDataPath {
	directory, entries := toolDataNames(id)
	if directory == "" || !filepath.IsAbs(home) {
		return nil
	}
	base := filepath.Join(home, directory)
	info, err := os.Lstat(base)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil
	}
	defer root.Close()
	var result []ToolDataPath
	for _, entry := range entries {
		info, err := root.Lstat(entry.name)
		if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			result = append(result, ToolDataPath{Key: entry.key, Path: filepath.Join(base, entry.name), Label: i18n.T(i18n.Chinese, entry.label)})
		}
	}
	return result
}

// RunToolUninstall keeps the package manager and the optional data cleanup in the visible PTY.
func RunToolUninstall(args []string) error {
	if len(args) < 3 || !filepath.IsAbs(args[2]) {
		return errors.New("invalid tool uninstall command")
	}
	id := ID(args[0])
	if (id == "codex" && os.Getenv("CODEX_HOME") != "") || (id == "claude" && os.Getenv("CLAUDE_CONFIG_DIR") != "") {
		return errors.New("tool data uses a custom directory")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return runToolUninstall(home, id, args[1], args[2:])
}

func runToolUninstall(home string, id ID, selection string, argv []string) error {
	keys := strings.Split(selection, ",")
	choices := ToolDataPaths(id, home)
	selected := make([]ToolDataPath, 0, len(keys))
	for _, key := range keys {
		match := false
		for _, path := range choices {
			if path.Key == key {
				selected = append(selected, path)
				match = true
				break
			}
		}
		if !match {
			return errors.New("selected tool data changed since confirmation")
		}
	}
	directory, _ := toolDataNames(id)
	deviceRoot := filepath.Join(home, directory)
	info, err := os.Lstat(deviceRoot)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("tool data directory changed during uninstall")
	}
	root, err := os.OpenRoot(deviceRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	command := exec.Command(argv[0], argv[1:]...)
	command.Env = envscrub.Environ()
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		return err
	}
	for _, item := range selected {
		if err := root.RemoveAll(filepath.Base(item.Path)); err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, "已清理", item.Path)
	}
	return nil
}
