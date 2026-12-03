package daemon

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tangoui/tango/sys/pty"
)

// launchable makes o a command Windows can start. A path stored without
// its extension (npm's shell script for Git Bash, which CreateProcess
// cannot run) gets the PATHEXT extension of the launcher next to it. An
// npm launcher (.cmd) would run through cmd.exe, whose quoting differs from
// the MSVCRT rules of the command line pty builds, so quoted arguments such
// as Codex's -c notify=[...] arrive mangled: run its Node.js script
// directly instead. Other commands are left alone.
func launchable(o pty.Options) pty.Options {
	if !filepath.IsAbs(o.Path) {
		return o
	}
	pathExt := envValue(o.Env, "PATHEXT")
	if o.Env == nil {
		pathExt = os.Getenv("PATHEXT")
	}
	if pathExt == "" {
		pathExt = ".COM;.EXE;.BAT;.CMD"
	}
	if !hasExtension(o.Path, pathExt) {
		for _, ext := range strings.Split(pathExt, ";") {
			if ext == "" || !isFile(o.Path+ext) {
				continue
			}
			if len(o.Args) > 0 && o.Args[0] == o.Path {
				o.Args = append([]string{o.Path + ext}, o.Args[1:]...)
			}
			o.Path += ext
			break
		}
	}
	switch strings.ToLower(filepath.Ext(o.Path)) {
	case ".cmd", ".bat":
		if node, script, ok := npmLauncher(o.Path, o.Env, pathExt); ok {
			args := []string{node, script}
			if len(o.Args) > 1 {
				args = append(args, o.Args[1:]...)
			}
			o.Path, o.Args = node, args
		}
	}
	return o
}

// npmScript finds the package script in an npm (cmd-shim) or pnpm
// launcher: "%dp0%\node_modules\...\cli.js" or "%~dp0\...\cli.js".
var npmScript = regexp.MustCompile(`"%~?dp0%?\\([^"\r\n]+?\.(?:js|cjs|mjs))"`)

// npmLauncher returns the Node.js executable and the script an npm launcher
// runs: node.exe next to the launcher when present, as the launcher does,
// else node from PATH.
func npmLauncher(launcher string, env []string, pathExt string) (node, script string, ok bool) {
	f, err := os.Open(launcher)
	if err != nil {
		return "", "", false
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	f.Close()
	if err != nil {
		return "", "", false
	}
	m := npmScript.FindSubmatch(data)
	if m == nil {
		return "", "", false
	}
	dir := filepath.Dir(launcher)
	script = filepath.Join(dir, string(m[1]))
	if !isFile(script) {
		return "", "", false
	}
	if local := filepath.Join(dir, "node.exe"); isFile(local) {
		return local, script, true
	}
	path := envValue(env, "PATH")
	if env == nil {
		path = os.Getenv("PATH")
	}
	for _, d := range filepath.SplitList(path) {
		if !filepath.IsAbs(d) {
			continue
		}
		for _, ext := range strings.Split(pathExt, ";") {
			if candidate := filepath.Join(d, "node"+ext); ext != "" && isFile(candidate) {
				return candidate, script, true
			}
		}
	}
	return "", "", false
}

// envValue returns the last value of key in env, case-insensitively, as
// Windows reads it.
func envValue(env []string, key string) string {
	value := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, key) {
			value = v
		}
	}
	return value
}

func hasExtension(path, pathExt string) bool {
	ext := filepath.Ext(path)
	if ext == "" {
		return false
	}
	for _, e := range strings.Split(pathExt, ";") {
		if strings.EqualFold(e, ext) {
			return true
		}
	}
	return false
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
