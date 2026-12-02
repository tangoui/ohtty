package migrate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"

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
