package app

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/daemon"
	"github.com/tangoui/ohtty/internal/platform/permissions"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/autostart"
	"github.com/tangoui/tango/sys/notify"
)

func configurePermissions(app *tango.App, service *daemon.Daemon, bundle string, login autostart.Options) {
	if !permissions.Available {
		return
	}
	service.SetPermissionHandlers(daemon.PermissionHandlers{
		Status: func(ctx context.Context) permissions.Snapshot {
			return permissions.Snapshot{
				Notification: permissions.NotificationStatus(ctx),
				FullDisk:     permissions.FullDiskStatus(),
				LoginItem:    loginStatus(login),
				HelperPath:   bundle,
				Automation:   permissions.AutomationStatus(),
			}
		},
		RequestNotifications: func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if permissions.NotificationStatus(ctx) != permissions.Undetermined {
				return nil
			}
			_, err := notify.RequestPermission(app)
			return err
		},
	})
}

func loginStatus(login autostart.Options) permissions.Status {
	if login.ID == "" {
		return permissions.Unknown
	}
	enabled, err := autostart.IsEnabled(login)
	switch {
	case err != nil:
		return permissions.Unknown
	case enabled && loginTargetsHelper(login):
		return permissions.Allowed
	default:
		return permissions.Denied
	}
}
