package permissions

import (
	"errors"
	"os"
)

type Status string

const (
	Unknown      Status = ""
	Undetermined Status = "undetermined"
	Denied       Status = "denied"
	Allowed      Status = "allowed"
	Limited      Status = "limited"
)

type AutomationTarget struct {
	Name, BundleID string
	Status         Status
}

type Snapshot struct {
	Notification, FullDisk, LoginItem Status
	HelperPath                        string
	Automation                        []AutomationTarget
}

type Panel string

const (
	Notifications Panel = "com.apple.Notifications-Settings.extension?com.ohtty.desktop.daemon"
	FullDisk      Panel = "com.apple.settings.PrivacySecurity.extension?Privacy_AllFiles"
	LocalNetwork  Panel = "com.apple.settings.PrivacySecurity.extension?Privacy_LocalNetwork"
	Automation    Panel = "com.apple.settings.PrivacySecurity.extension?Privacy_Automation"
	LoginItems    Panel = "com.apple.LoginItems-Settings.extension"
)

func notificationStatus(raw int) Status {
	switch raw {
	case 0:
		return Undetermined
	case 1:
		return Denied
	case 2:
		return Allowed
	case 3, 4:
		return Limited
	default:
		return Unknown
	}
}

func automationStatus(raw int32) Status {
	switch raw {
	case 0:
		return Allowed
	case -1743:
		return Denied
	case -1744:
		return Undetermined
	default:
		return Unknown
	}
}

func diskStatus(err error) Status {
	switch {
	case err == nil:
		return Allowed
	case errors.Is(err, os.ErrPermission):
		return Denied
	default:
		return Unknown
	}
}
