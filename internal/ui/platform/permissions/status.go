package permissions

import (
	"errors"
	"os"

	"github.com/tangoui/ohtty/internal/core/platform/permissions"
)

type Panel string

const (
	Notifications Panel = "com.apple.Notifications-Settings.extension?com.ohtty.desktop.daemon"
	FullDisk      Panel = "com.apple.settings.PrivacySecurity.extension?Privacy_AllFiles"
	LocalNetwork  Panel = "com.apple.settings.PrivacySecurity.extension?Privacy_LocalNetwork"
	Automation    Panel = "com.apple.settings.PrivacySecurity.extension?Privacy_Automation"
	LoginItems    Panel = "com.apple.LoginItems-Settings.extension"
)

func notificationStatus(raw int) permissions.Status {
	switch raw {
	case 0:
		return permissions.Undetermined
	case 1:
		return permissions.Denied
	case 2:
		return permissions.Allowed
	case 3, 4:
		return permissions.Limited
	default:
		return permissions.Unknown
	}
}

func automationStatus(raw int32) permissions.Status {
	switch raw {
	case 0:
		return permissions.Allowed
	case -1743:
		return permissions.Denied
	case -1744:
		return permissions.Undetermined
	default:
		return permissions.Unknown
	}
}

func diskStatus(err error) permissions.Status {
	switch {
	case err == nil:
		return permissions.Allowed
	case errors.Is(err, os.ErrPermission):
		return permissions.Denied
	default:
		return permissions.Unknown
	}
}
