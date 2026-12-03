package daemon

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/tango/sys/pty"
)

// launchable makes o a command Windows can start. A path stored without
// its extension (npm's shell script for Git Bash, which CreateProcess
// cannot run) gets the PATHEXT extension of the launcher next to it. An
// npm launcher (.cmd) would run through cmd.exe, which cuts quoted
// arguments such as say="a & b" at the ampersand, so the program it starts
// runs directly instead: its Node.js script, or the native executable some
// packages (Claude Code) ship. Other commands are left alone.
func launchable(o pty.Options) pty.Options {
	o, pathExt := withExtension(o)
	if target, ok := npmTarget(o.Path, o.Env, pathExt); ok && target.missing == "" {
		args := slices.Clone(target.argv)
		if len(o.Args) > 1 {
			args = append(args, o.Args[1:]...)
		}
		o.Path, o.Args = target.argv[0], args
	}
	return o
}

// launchProblem reports a launcher that cannot start because the program it
// runs is gone, as after an interrupted update of an npm package, before a
// terminal shows cmd.exe's message about it.
func launchProblem(o pty.Options) error {
	o, pathExt := withExtension(o)
	if target, ok := npmTarget(o.Path, o.Env, pathExt); ok && target.missing != "" {
		program := strings.TrimSuffix(filepath.Base(o.Path), filepath.Ext(o.Path))
		return i18n.NewError("backend.launcherTargetMissing", "program", program, "path", target.missing)
	}
	return nil
}

// withExtension completes an absolute path stored without an executable
// extension, and returns the PATHEXT list it used.
func withExtension(o pty.Options) (pty.Options, string) {
	pathExt := envValue(o.Env, "PATHEXT")
	if o.Env == nil {
		pathExt = os.Getenv("PATHEXT")
	}
	if pathExt == "" {
		pathExt = ".COM;.EXE;.BAT;.CMD"
	}
	if !filepath.IsAbs(o.Path) || hasExtension(o.Path, pathExt) {
		return o, pathExt
	}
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
	return o, pathExt
}

// npmProgram finds the paths an npm (cmd-shim) or pnpm launcher names
// relative to itself: "%dp0%\node_modules\...\cli.js", "%~dp0\...\cli.js",
// or a native executable such as "%dp0%\node_modules\...\bin\claude.exe".
var npmProgram = regexp.MustCompile(`"%~?dp0%?\\([^"\r\n]+?\.(?:js|cjs|mjs|exe))"`)

// launcherProgram returns the program a launcher runs, relative to it: its
// script, or else its executable. The node.exe it checks for first is the
// interpreter, not the program.
func launcherProgram(data []byte) string {
	var native string
	for _, m := range npmProgram.FindAllSubmatch(data, -1) {
		name := string(m[1])
		switch ext := strings.ToLower(filepath.Ext(name)); {
		case ext != ".exe":
			return name
		case native == "" && !strings.EqualFold(filepath.Base(name), "node.exe"):
			native = name
		}
	}
	return native
}

// launcherTarget is what an npm launcher runs: argv starts the program
// (node and the script, or the executable). missing names the program when
// it is not on disk.
type launcherTarget struct {
	argv    []string
	missing string
}

// npmTarget reads the npm launcher at path (a .cmd or .bat). A script runs
// with node.exe next to the launcher when present, as the launcher does,
// else node from PATH.
func npmTarget(path string, env []string, pathExt string) (launcherTarget, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat":
	default:
		return launcherTarget{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return launcherTarget{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	f.Close()
	if err != nil {
		return launcherTarget{}, false
	}
	program := launcherProgram(data)
	if program == "" {
		return launcherTarget{}, false
	}
	dir := filepath.Dir(path)
	program = filepath.Join(dir, program)
	if !isFile(program) {
		return launcherTarget{missing: program}, true
	}
	if strings.EqualFold(filepath.Ext(program), ".exe") {
		return launcherTarget{argv: []string{program}}, true
	}
	if local := filepath.Join(dir, "node.exe"); isFile(local) {
		return launcherTarget{argv: []string{local, program}}, true
	}
	search := envValue(env, "PATH")
	if env == nil {
		search = os.Getenv("PATH")
	}
	for _, d := range filepath.SplitList(search) {
		if !filepath.IsAbs(d) {
			continue
		}
		for _, ext := range strings.Split(pathExt, ";") {
			if node := filepath.Join(d, "node"+ext); ext != "" && isFile(node) {
				return launcherTarget{argv: []string{node, program}}, true
			}
		}
	}
	return launcherTarget{}, false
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
