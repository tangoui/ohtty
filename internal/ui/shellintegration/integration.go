package shellintegration

import (
	"embed"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/ohtty/internal/core/appenv"
	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/tango/sys/pty"
)

//go:embed scripts/*
var scripts embed.FS

// Prepare adds ohtty's shell integration. On macOS the shell also starts as
// a login shell, as Terminal and iTerm do: an app opened from the Dock only
// inherits launchd's minimal PATH, and tools such as Homebrew add themselves
// in the login profile (~/.zprofile).
func Prepare(root string, opts *pty.Options) error {
	return prepare(root, opts, runtime.GOOS == "darwin")
}

func prepare(root string, opts *pty.Options, login bool) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	name := filepath.Base(opts.Path)
	if name != "zsh" && name != "bash" && name != "fish" {
		if login && len(opts.Args) != 0 {
			opts.Args[0] = "-" + name
		}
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
	for _, file := range []string{"zshenv", "zprofile", "zshrc", "bashrc", "fish.fish"} {
		body, _ := scripts.ReadFile("scripts/" + file)
		target := filepath.Join(dir, file)
		if strings.HasPrefix(file, "z") {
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
		if login {
			opts.Args[0] = "-zsh"
		}
	case "bash":
		// A login bash ignores --rcfile, so the wrapper reads the login
		// profile itself instead of ~/.bashrc.
		opts.Args = append(opts.Args[:1], "--rcfile", filepath.Join(dir, "bashrc"), "-i")
		if login {
			env = append(env, "OHTTY_LOGIN_SHELL=1")
		}
	case "fish":
		path := strings.ReplaceAll(filepath.Join(dir, "fish.fish"), "'", "\\'")
		opts.Args = append(opts.Args[:1], "-i", "-C", "source '"+path+"'")
		if login {
			opts.Args = append(opts.Args, "-l")
		}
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
