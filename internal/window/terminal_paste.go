package window

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/ui/terminal"
)

// pastePaths turns local files into terminal input as other terminals do
// on a drop: each path quoted for the shell, separated by spaces. Agents
// such as Codex and Claude Code attach an image whose path is pasted.
func pastePaths(paths []string, windows bool) string {
	quoted := make([]string, 0, len(paths))
	for _, path := range paths {
		if path != "" {
			quoted = append(quoted, shellPath(path, windows))
		}
	}
	return strings.Join(quoted, " ")
}

func shellPath(path string, windows bool) string {
	if windows {
		if strings.ContainsAny(path, " &()[]{}^=;!'+,`~%") {
			return `"` + path + `"`
		}
		return path
	}
	var b strings.Builder
	for _, r := range path {
		if r < 0x80 && !isPlainPathByte(byte(r)) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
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
	if w.paneSSHHost(pane) != "" {
		return false
	}
	app := w.manager.app
	if files, err := clipboard.ReadFiles(app); err == nil && len(files) != 0 {
		widget.Paste(pastePaths(files, runtime.GOOS == "windows"))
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
	widget.Paste(pastePaths([]string{path}, runtime.GOOS == "windows"))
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
