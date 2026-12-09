package window

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/sys/pty"
	"github.com/tangoui/tango/ui/terminal"
)

type pathShell int

const (
	posixShell pathShell = iota
	powershell
	cmdShell
	gitBashShell
	wslShell
	windowsAgent
)

func identifyPathShell(program string, windows bool) (pathShell, bool) {
	name := program[strings.LastIndexAny(program, `/\`)+1:]
	switch strings.TrimSuffix(strings.ToLower(name), ".exe") {
	case "pwsh", "powershell":
		return powershell, true
	case "cmd":
		return cmdShell, true
	case "wsl":
		return wslShell, true
	case "bash", "sh", "zsh", "dash", "ksh", "fish", "git-bash":
		if windows {
			return gitBashShell, true
		}
		return posixShell, true
	}
	return posixShell, false
}

func (w *Window) acceptsLocalPaths(id string) bool {
	if w.paneSSHHost(id) != "" {
		return false
	}
	p := w.state.Session(w.view.session).Pane(id)
	return p != nil && !p.CurrentDirRemote && !strings.EqualFold(p.Foreground, "ssh") && !strings.EqualFold(p.Foreground, "ssh.exe")
}

// Foreground is the most recent shell-integration observation. LastCommand
// on a shell pane is the executable name recorded by the daemon at launch.
func (w *Window) panePathShell(id string) pathShell {
	windows := runtime.GOOS == "windows"
	if p := w.state.Session(w.view.session).Pane(id); p != nil {
		if shell, ok := identifyPathShell(p.Foreground, windows); ok {
			return shell
		}
		if p.Command.Kind == model.Shell {
			if shell, ok := identifyPathShell(p.LastCommand, windows); ok {
				return shell
			}
		} else if windows && p.Command.Kind != "" {
			return windowsAgent
		}
	}
	shell, _ := pty.DefaultShell()
	result, _ := identifyPathShell(shell, windows)
	return result
}

func pastePaths(paths []string, shell pathShell) string {
	quoted := make([]string, 0, len(paths))
	for _, path := range paths {
		// Control bytes are terminal input, even if they are legal filename bytes.
		if strings.IndexFunc(path, func(r rune) bool { return r < ' ' || r == 0x7f }) >= 0 {
			return ""
		}
		if path != "" {
			quoted = append(quoted, shellPath(path, shell))
		}
	}
	return strings.Join(quoted, " ")
}

var psApostrophes = strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛")

func shellPath(path string, shell pathShell) string {
	switch shell {
	case powershell:
		return "'" + psApostrophes.Replace(path) + "'"
	case cmdShell, windowsAgent:
		if strings.ContainsAny(path, " &()[]{}^=;!'+,`~%$") {
			if shell == cmdShell {
				// Interactive cmd expands %NAME% inside quotes. After each percent,
				// expand a zero-length substring of CD to separate it from its name.
				path = strings.ReplaceAll(path, "%", "%%CD:~0,0%")
			}
			// Leave trailing slashes outside the quotes for native argv parsers.
			prefix := strings.TrimRight(path, `\`)
			return `"` + prefix + `"` + path[len(prefix):]
		}
		return path
	case gitBashShell, wslShell:
		path = strings.ReplaceAll(path, `\`, "/")
		if shell == wslShell && len(path) >= 3 && path[1:3] == ":/" {
			path = "/mnt/" + strings.ToLower(path[:1]) + path[2:]
		}
	}
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		c := path[i]
		if c < 0x80 && !isPlainPathByte(c) {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

func isPlainPathByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("/._-+,:@%=", c) >= 0
}

// pasteClipboardFiles pastes what a paste shortcut found instead of text:
// the paths of files copied in the file manager, or an image saved to a
// temporary PNG. Local paths mean nothing to a remote shell, so SSH panes
// paste nothing.
func (w *Window) pasteClipboardFiles(pane string, widget *terminal.ViewW) bool {
	if !w.acceptsLocalPaths(pane) {
		return false
	}
	app := w.manager.app
	if files, err := clipboard.ReadFiles(app); err == nil && len(files) != 0 {
		widget.Paste(pastePaths(files, w.panePathShell(pane)))
		return true
	}
	image, err := clipboard.ReadImage(app)
	if err != nil || len(image) == 0 {
		return false
	}
	path, err := saveClipboardImage(os.TempDir(), image)
	if err != nil {
		w.fileActionError(err)
		return false
	}
	widget.Paste(pastePaths([]string{path}, w.panePathShell(pane)))
	return true
}

func saveClipboardImage(root string, png []byte) (string, error) {
	dir := filepath.Join(root, "ohtty-paste")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "image-*.png")
	if err != nil {
		return "", err
	}
	if _, err = file.Write(png); err == nil {
		err = file.Close()
	} else {
		file.Close()
	}
	if err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}
