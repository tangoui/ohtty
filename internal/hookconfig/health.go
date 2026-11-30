package hookconfig

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/pelletier/go-toml/v2"
)

type NotifyHealth struct {
	Target             string
	TargetExecutable   bool
	Chain              bool
	Original           string
	OriginalExecutable bool
	Rewritten          bool
}

func codexNotify(data []byte) ([]string, error) {
	var cfg struct {
		Notify []string `toml:"notify"`
	}
	err := toml.Unmarshal(data, &cfg)
	return cfg.Notify, err
}

func HasNotifyChain(changes []Change) bool {
	for _, change := range changes {
		if filepath.Base(change.Path) != "config.toml" {
			continue
		}
		argv, err := codexNotify(change.After)
		if err == nil && len(argv) >= 3 && argv[1] == "notify-chain" {
			return true
		}
	}
	return false
}

func (c Config) Health() (NotifyHealth, error) {
	var h NotifyHealth
	data, _, _, err := read(filepath.Join(c.Home, ".codex", "config.toml"))
	if err != nil {
		return h, err
	}
	current, err := codexNotify(data)
	if err != nil {
		return h, err
	}
	expected, err := c.expectedNotify()
	if err != nil {
		return h, err
	}
	h.Rewritten = len(expected) > 0 && !slices.Equal(expected, current)
	chain := current
	if h.Rewritten {
		chain = expected
	}
	if len(chain) < 2 || !managedNotify(chain, chain[0]) {
		return h, nil
	}
	if len(expected) == 0 && chain[0] != c.Executable && chain[1] != "notify-chain" {
		return h, nil
	}
	h.Target = chain[0]
	h.TargetExecutable = canExecute(h.Target)
	if chain[1] == "notify-chain" && len(chain) >= 3 {
		h.Chain = true
		h.Original = chain[2]
		h.OriginalExecutable = canExecute(h.Original)
	}
	return h, nil
}

func canExecute(path string) bool {
	info, err := exec.LookPath(path)
	if err != nil {
		return false
	}
	stat, err := os.Stat(info)
	return err == nil && stat.Mode().IsRegular()
}

func managedNotify(args []string, program string) bool {
	return len(args) >= 2 && args[0] == program && ((args[1] == "notify-chain" && len(args) >= 3) || (args[1] == "notify" && len(args) == 3 && args[2] == "codex"))
}

func (c Config) expectedNotify() ([]string, error) {
	data, err := os.ReadFile(c.healthFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var args []string
	if err := json.Unmarshal(data, &args); err != nil {
		return nil, err
	}
	return args, nil
}

func (c Config) healthFile() string { return filepath.Join(c.Root, "codex-notify.json") }

func (c Config) recordNotify(changes []Change) error {
	for _, change := range changes {
		if change.Path != filepath.Join(c.Home, ".codex", "config.toml") {
			continue
		}
		argv, err := codexNotify(change.After)
		if err != nil {
			return err
		}
		if !managedNotify(argv, c.Executable) {
			argv = nil
		}
		content, err := json.Marshal(argv)
		if err != nil {
			return err
		}
		return write(c.healthFile(), content, 0600)
	}
	return nil
}
