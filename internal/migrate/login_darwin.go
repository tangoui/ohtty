package migrate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/tango/sys/autostart"
)

func RemoveOldLoginItem() error {
	item := autostart.Options{ID: "com.ohssh.desktop.daemon"}
	account, accountErr := user.Current()
	home, homeErr := os.UserHomeDir()
	if accountErr == nil && homeErr == nil && home == account.HomeDir {
		target := "gui/" + strconv.Itoa(os.Getuid()) + "/" + item.ID
		if exec.Command("/bin/launchctl", "print", target).Run() == nil {
			if output, err := exec.Command("/bin/launchctl", "bootout", target).CombinedOutput(); err != nil {
				return errors.Join(autostart.Disable(item), fmt.Errorf("%w: %s", err, output))
			}
		}
	}
	return autostart.Disable(item)
}

func NotifyAfterMigration(profile ipc.Profile, request func()) {
	account, accountErr := user.Current()
	home, homeErr := os.UserHomeDir()
	if profile.LegacyRoot == "" || profile.Scope != "" ||
		accountErr != nil || homeErr != nil || home != account.HomeDir {
		return
	}
	file, err := os.OpenFile(filepath.Join(profile.Root, "ohtty-notification-requested"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	file.Close()
	request()
}
