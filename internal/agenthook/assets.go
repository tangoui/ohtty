package agenthook

import (
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const claudeAssets = "assets/claude/ohtty-attention"

//go:embed all:assets/claude
var embeddedPlugins embed.FS

func ClaudePlugin(dataDir string) (string, error) {
	tree, err := fs.Sub(embeddedPlugins, claudeAssets)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	err = fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		payload, err := fs.ReadFile(tree, name)
		if err == nil {
			payload, err = pluginFile(name, payload)
		}
		if err == nil {
			fmt.Fprintf(hash, "%s\x00%d\x00", name, len(payload))
			_, _ = hash.Write(payload)
		}
		return err
	})
	if err != nil {
		return "", err
	}
	base := filepath.Join(dataDir, "agent-resources", "claude")
	target := filepath.Join(base, fmt.Sprintf("%x", hash.Sum(nil)))
	plugin := filepath.Join(target, "ohtty-attention")
	if info, err := os.Lstat(plugin); err == nil && info.IsDir() {
		return plugin, nil
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	temp, err := os.MkdirTemp(base, ".extract-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	err = fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dest := filepath.Join(temp, "ohtty-attention", filepath.FromSlash(name))
		if entry.IsDir() {
			return os.MkdirAll(dest, 0700)
		}
		payload, err := fs.ReadFile(tree, name)
		if err != nil {
			return err
		}
		if payload, err = pluginFile(name, payload); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if strings.HasPrefix(name, "bin/") {
			mode = 0700
		}
		return os.WriteFile(dest, payload, mode)
	})
	if err != nil {
		return "", err
	}
	if err := os.Rename(temp, target); err != nil {
		if info, statErr := os.Lstat(plugin); statErr != nil || !info.IsDir() {
			return "", err
		}
	}
	return plugin, nil
}

// windowsHookCommand reports a Claude event from PowerShell. Claude Code
// runs a shell-form hook with Git Bash on Windows, and with PowerShell when
// it finds no Git Bash, which cannot start report.sh; "shell": "powershell"
// makes every machine take the same path. A Claude Code without the shell
// field gives the command to Git Bash, which stops at the & without running
// anything.
const windowsHookCommand = "$env:OHTTY_HOOK_SOURCE='launch'; & $env:OHTTY_HOOK_EXECUTABLE notify claude"

// pluginFile returns the content of the plugin file name for this platform:
// on Windows the hooks run windowsHookCommand instead of report.sh.
func pluginFile(name string, payload []byte) ([]byte, error) {
	if runtime.GOOS != "windows" || name != "hooks/hooks.json" {
		return payload, nil
	}
	var config map[string]any
	if err := json.Unmarshal(payload, &config); err != nil {
		return nil, err
	}
	events, _ := config["hooks"].(map[string]any)
	for _, groups := range events {
		list, _ := groups.([]any)
		for _, group := range list {
			entry, _ := group.(map[string]any)
			hooks, _ := entry["hooks"].([]any)
			for _, h := range hooks {
				hook, _ := h.(map[string]any)
				if command, _ := hook["command"].(string); strings.Contains(command, "report.sh") {
					// PowerShell starts slower than sh.
					hook["shell"], hook["command"], hook["timeout"] = "powershell", windowsHookCommand, 10
				}
			}
		}
	}
	return json.MarshalIndent(config, "", "  ")
}
