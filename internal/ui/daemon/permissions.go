package daemon

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
)

type PermissionHandlers struct {
	Status               func(context.Context) permissions.Snapshot
	RequestNotifications func() error
}

// SetPermissionHandlers is called before Serve starts accepting connections.
func (d *Daemon) SetPermissionHandlers(handlers PermissionHandlers) {
	d.permissions = handlers
}

func (d *Daemon) permissionControl(op string) ipc.Result {
	if op == "requestMacOSNotifications" {
		if d.permissions.RequestNotifications == nil {
			return fail(ipc.ErrProtocol)
		}
		if err := d.permissions.RequestNotifications(); err != nil {
			return fail(err)
		}
	}
	if d.permissions.Status == nil {
		return fail(ipc.ErrProtocol)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	status := d.permissions.Status(ctx)
	return ipc.Result{Permissions: &status}
}
