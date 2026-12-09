package legacyapp

import (
	"github.com/tangoui/ohtty/internal/core/i18n"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tangoui/ohtty/internal/core/hookconfig"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

const BundleName = "ohssh.app"
const BundleID = "com.ohtty.desktop.legacy-notify"

type Status struct {
	Installed bool
	Sessions  int
	CanRemove bool
}

func Sibling(executable string) string {
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if filepath.Base(bundle) != "ohtty.app" {
		return ""
	}
	return filepath.Join(filepath.Dir(bundle), BundleName)
}

func Installed(path string) bool {
	if runtime.GOOS != "darwin" || path == "" {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleIdentifier", "raw", filepath.Join(path, "Contents", "Info.plist")).Output()
	return err == nil && strings.TrimSpace(string(out)) == BundleID
}

func Check(home, executable string) (Status, error) {
	legacy := Sibling(executable)
	if !Installed(legacy) {
		return Status{}, nil
	}
	status := Status{Installed: true}
	profile, err := ipc.NewProfile("")
	if err != nil {
		return status, err
	}
	all, err := exec.Command("/bin/ps", "-axww", "-o", "command=").Output()
	if err != nil {
		return status, err
	}
	if profile.LegacyRoot != "" {
		status.Sessions = countOldSessions(string(all), profile.LegacyRoot)
	}
	if status.Sessions != 0 {
		return status, nil
	}
	config := hookconfig.Config{Home: home, Root: profile.Root, Executable: executable}
	clean, err := config.LegacyEntryUnused(filepath.Join(legacy, "Contents", "MacOS", "ohssh"))
	status.CanRemove = clean && err == nil
	return status, err
}

func countOldSessions(processes, root string) int {
	count := 0
	for line := range strings.SplitSeq(processes, "\n") {
		if strings.Contains(line, " pty-host "+root+" ") || strings.Contains(line, " chat-host "+root+" ") {
			count++
		}
	}
	return count
}

func Remove(home, executable string) error {
	status, err := Check(home, executable)
	if err != nil {
		return err
	}
	path := Sibling(executable)
	if !status.CanRemove || !Installed(path) {
		return i18n.NewError("system.removeLegacy")
	}
	return os.RemoveAll(path)
}
