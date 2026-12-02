package shellintegration

import (
	"embed"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/ohtty/internal/appenv"
	"github.com/tangoui/ohtty/internal/envscrub"
	"github.com/tangoui/tango/sys/pty"
)

//go:embed scripts/*
var scripts embed.FS

func Prepare(root string, opts *pty.Options) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	name := filepath.Base(opts.Path)
	if name != "zsh" && name != "bash" && name != "fish" {
		return nil
	}
	env := opts.Env
	if env == nil {
		env = envscrub.Environ()
	}
	if appenv.FromList(env, "SHELL_INTEGRATED") != "" {
		return nil
	}
	dir := filepath.Join(root, "shell-v1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for _, file := range []string{"zshenv", "zshrc", "bashrc", "fish.fish"} {
		body, _ := scripts.ReadFile("scripts/" + file)
		target := filepath.Join(dir, file)
		if file == "zshrc" || file == "zshenv" {
			target = filepath.Join(dir, "."+file)
		}
		if err := os.WriteFile(target, body, 0600); err != nil {
			return err
		}
	}
	switch name {
	case "zsh":
		original := envValue(env, "ZDOTDIR")
		if original == "" {
			original = envValue(env, "HOME")
		}
		env = append(env, "OHTTY_ORIGINAL_ZDOTDIR="+original, "ZDOTDIR="+dir)
	case "bash":
		opts.Args = append(opts.Args[:1], "--rcfile", filepath.Join(dir, "bashrc"), "-i")
	case "fish":
		path := strings.ReplaceAll(filepath.Join(dir, "fish.fish"), "'", "\\'")
		opts.Args = append(opts.Args[:1], "-i", "-C", "source '"+path+"'")
	}
	opts.Env = append(env, "OHTTY_SHELL_INTEGRATED=1")
	return nil
}

func envValue(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if value, ok := strings.CutPrefix(env[i], name+"="); ok {
			return value
		}
	}
	return ""
}

// RemoteBashRC returns the same OSC integration for use with a temporary
// descriptor on the remote shell.
func RemoteBashRC() string {
	body, _ := scripts.ReadFile("scripts/bashrc")
	return string(body)
}
