package app

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	permissionui "github.com/tangoui/ohtty/internal/ui/platform/permissions"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/autostart"
	"github.com/tangoui/tango/sys/notify"
)

type notificationAuthorization struct {
	status  func(context.Context) permissions.Status
	request func() (bool, error)
	marker  string

	mu      sync.Mutex
	pending *notificationRequest
}

type notificationRequest struct {
	done chan struct{}
	err  error
}

func newNotificationAuthorization(app *tango.App, root string) *notificationAuthorization {
	if !permissionui.Available {
		return nil
	}
	p := &notificationAuthorization{
		status:  permissionui.NotificationStatus,
		request: func() (bool, error) { return notify.RequestPermission(app) },
	}
	if id := permissionui.NotificationBundleID(); id != "" {
		p.marker = filepath.Join(root, "ohtty-notification-requested."+id)
	}
	return p
}

func (p *notificationAuthorization) currentStatus() permissions.Status {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return p.status(ctx)
}

func (p *notificationAuthorization) requestUndetermined(manual bool) error {
	p.mu.Lock()
	pending := p.pending
	if pending == nil {
		if !manual {
			if p.marker == "" {
				p.mu.Unlock()
				return nil
			}
			if _, err := os.Stat(p.marker); err == nil {
				p.mu.Unlock()
				return nil
			}
		}
		pending = &notificationRequest{done: make(chan struct{})}
		p.pending = pending
		go p.runRequest(pending)
	}
	p.mu.Unlock()
	if manual {
		<-pending.done
		return pending.err
	}
	return nil
}

func (p *notificationAuthorization) runRequest(pending *notificationRequest) {
	if p.currentStatus() == permissions.Undetermined {
		_, pending.err = p.request()
		if pending.err != nil {
			log.Printf("request notification permission: %v", pending.err)
		} else if p.marker != "" {
			if err := os.WriteFile(p.marker, nil, 0600); err != nil {
				log.Printf("record notification permission request: %v", err)
			}
		}
	}
	p.mu.Lock()
	p.pending = nil
	close(pending.done)
	p.mu.Unlock()
}

func configurePermissions(service *daemon.Daemon, p *notificationAuthorization, bundle string, login autostart.Options) {
	service.SetPermissionHandlers(daemon.PermissionHandlers{
		Status: func(ctx context.Context) permissions.Snapshot {
			return permissions.Snapshot{
				Notification: p.status(ctx),
				FullDisk:     permissionui.FullDiskStatus(),
				LoginItem:    loginStatus(login),
				HelperPath:   bundle,
				Automation:   permissionui.AutomationStatus(),
			}
		},
		RequestNotifications: func() error { return p.requestUndetermined(true) },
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
