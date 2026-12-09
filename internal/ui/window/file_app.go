package window

import (
	"os/exec"
	"strings"
)

type fileApplication struct{ name, target string }

func (w *Window) launchFileApplication(target, path string) {
	if target == "" {
		return
	}
	go func() {
		cmd := fileApplicationCommand(target, path)
		if err := cmd.Start(); err != nil {
			w.post(func() { w.fileActionError(err) })
			return
		}
		// Wait for the platform opener so a rejected launch is reported. Editor
		// processes may outlive this window.
		if err := cmd.Wait(); err != nil {
			w.post(func() { w.fileActionError(err) })
		}
	}()
}

func pathFileEditors() []fileApplication {
	var installed []fileApplication
	for _, pair := range []fileApplication{{"VS Code", "code"}, {"Cursor", "cursor"}, {"Zed", "zed"}} {
		if path, err := exec.LookPath(pair.target); err == nil {
			installed = append(installed, fileApplication{pair.name, path})
		}
	}
	return installed
}

func editorCommand(application, path string) *exec.Cmd {
	if strings.HasSuffix(strings.ToLower(application), ".cmd") {
		// Shell-based launchers can interpret project filenames. Discover a
		// native executable alongside the launcher when possible.
		application = strings.TrimSuffix(application, ".cmd") + ".exe"
	}
	return exec.Command(application, path)
}
