//go:build !darwin

package window

import "os/exec"

func installedFileEditors() []fileApplication { return pathFileEditors() }
func fileDefaultBrowser() string              { return "" }

func fileApplicationCommand(target, path string) *exec.Cmd {
	return editorCommand(target, path)
}
