package main

import (
	"encoding/json"
	"log"

	"github.com/tangoui/ohssh/internal/daemon"
	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/sys/notify"
)

type notificationTarget struct {
	Session, Pane string
	Sequence      uint64
}

type nativeNotifier struct{ app *tango.App }

func (n nativeNotifier) Send(title string, e model.AttentionEvent, silent bool) (string, error) {
	target := notificationTarget{e.SessionID, e.PaneID, e.Sequence}
	data, _ := json.Marshal(target)
	return notify.Send(n.app, notify.Message{
		Title: title, Subtitle: e.Reason.Label(), Body: e.Summary, Silent: silent, Data: string(data),
	})
}
func (n nativeNotifier) Remove(id string) error { return notify.RemoveDelivered(n.app, id) }

func routeNotification(app *tango.App, d *daemon.Daemon, profile ipc.Profile, status string, target notificationTarget) {
	if !d.OpenAttention(target.Session, target.Pane, target.Sequence) {
		return
	}
	if status != "" {
		_ = notify.RemoveDelivered(app, status)
	}
	openPane(profile, target.Session, target.Pane, false)
}

func openPane(profile ipc.Profile, session, pane string, settings bool) {
	args := windowArgs(profile, session)
	if pane != "" {
		args = append(args, "--pane", pane)
	}
	if settings {
		args = append(args, "--settings")
	}
	if err := appctl.LaunchMain(args...); err != nil {
		log.Printf("打开窗口: %v", err)
	}
}
