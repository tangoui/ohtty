package agenthook

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
