package hookconfig

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
)

type Config struct{ Home, Root, Executable string }
type Change struct {
	Path          string
	Before, After []byte
	existed       bool
	remove        bool
	mode          os.FileMode
}

func (c Config) Preview(undo bool) ([]Change, error) {
	codex := filepath.Join(c.Home, ".codex")
	paths := []string{filepath.Join(c.Home, ".claude", "settings.json"), filepath.Join(codex, "hooks.json"), filepath.Join(codex, "config.toml")}
	// Quote only the executable. The agent argument is a fixed literal.
	commands := []string{c.notifyCommand("claude"), c.notifyCommand("codex")}
	events := [][]string{{"Notification", "Stop", "PreToolUse", "PostToolUse", "PermissionRequest"}, {"PermissionRequest", "PostToolUse"}}
	var changes []Change
	for index, path := range paths {
		old, mode, exists, err := read(path)
		if err != nil {
			return nil, err
		}
		var next []byte
		if index < 2 {
			next, err = editJSON(old, events[index], commands[index], undo, index == 1)
		} else {
			next, err = editNotify(old, c.Executable, undo)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if !bytes.Equal(old, next) {
			changes = append(changes, Change{Path: path, Before: old, After: next, mode: mode, existed: exists})
		}
	}
	return changes, nil
}

func (c Config) notifyCommand(agent string) string {
	return "'" + strings.ReplaceAll(c.Executable, "'", "'\\''") + "' notify " + agent
}

func (c Change) Diff(context int) string {
	result, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(string(c.Before)), B: difflib.SplitLines(string(c.After)), FromFile: c.Path, ToFile: c.Path, Context: context,
	})
	return result
}

func read(path string) ([]byte, os.FileMode, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0600, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return nil, 0, false, fmt.Errorf("%s must be a regular configuration file", path)
	}
	b, err := os.ReadFile(path)
	return b, info.Mode().Perm(), true, err
}

func (c Config) Apply(changes []Change) error {
	if len(changes) == 0 {
		return nil
	}
	for _, change := range changes {
		if err := validate(change); err != nil {
			return err
		}
	}
	backup := filepath.Join(c.Root, "hook-backups", rand.Text())
	if err := os.MkdirAll(backup, 0700); err != nil {
		return err
	}
	for _, change := range changes {
		if change.existed {
			if err := os.WriteFile(filepath.Join(backup, filepath.Base(change.Path)), change.Before, 0600); err != nil {
				return err
			}
		}
	}
	for i, change := range changes {
		err := validate(change)
		if err == nil {
			if change.remove {
				err = os.Remove(change.Path)
			} else {
				err = write(change.Path, change.After, change.mode)
			}
		}
		if err != nil {
			return errors.Join(err, rollback(changes[:i]))
		}
	}
	if err := c.recordNotify(changes); err != nil {
		return errors.Join(err, rollback(changes))
	}
	return nil
}

func validate(change Change) error {
	current, _, exists, err := read(change.Path)
	if err != nil {
		return err
	}
	if exists != change.existed || !bytes.Equal(current, change.Before) {
		return fmt.Errorf("%s changed since preview", change.Path)
	}
	return nil
}

func rollback(changes []Change) error {
	var failures error
	for i := len(changes) - 1; i >= 0; i-- {
		change := changes[i]
		current, _, exists, err := read(change.Path)
		if err != nil || exists == change.remove || !bytes.Equal(current, change.After) {
			failures = errors.Join(failures, fmt.Errorf("could not roll back %s", change.Path))
			continue
		}
		if change.existed {
			err = write(change.Path, change.Before, change.mode)
		} else {
			err = os.Remove(change.Path)
		}
		failures = errors.Join(failures, err)
	}
	return failures
}

func write(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".ohtty-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = file.Chmod(mode)
	if err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
