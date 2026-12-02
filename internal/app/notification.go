package app

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/daemon"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/ohtty/internal/platform/permissions"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/sys/notify"
)

type notificationTarget struct {
	Session, Pane string
	Tab           string `json:",omitempty"`
	Sequence      uint64
	TerminalHost  model.TerminalHost `json:",omitzero"`
}

func targetForEvent(e model.AttentionEvent) notificationTarget {
	pane := e.PaneID
	if pane == e.TabID {
		pane = ""
	}
	return notificationTarget{Session: e.SessionID, Pane: pane, Tab: e.TabID, Sequence: e.Sequence, TerminalHost: e.TerminalHost}
}

func notificationData(target notificationTarget) []byte {
	data, _ := json.Marshal(target)
	if len(data) <= notify.MaxDataBytes {
		return data
	}
	// Keep the locator usable when a deep working directory or several long
	// session markers exceed Tango's notification data limit.
	target.TerminalHost.CWD = ""
	data, _ = json.Marshal(target)
	if len(data) <= notify.MaxDataBytes {
		return data
	}
	host := target.TerminalHost
	target.TerminalHost = model.TerminalHost{
		BundleID: terminalBundleID(host), OrcaTerminal: host.OrcaTerminal,
		ITermSessionID: host.ITermSessionID, TTY: host.TTY,
	}
	data, _ = json.Marshal(target)
	return data
}

type nativeNotifier struct {
	app        *tango.App
	authorized bool
}

func (n *nativeNotifier) Send(title string, e model.AttentionEvent, silent bool) (string, error) {
	if permissions.Available {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		status := permissions.NotificationStatus(ctx)
		cancel()
		// Tango sends an implicit authorization request on its first Send.
		// Only use it once macOS reports an existing full grant.
		if status != permissions.Allowed {
			n.authorized = false
			return "", nil
		}
		if !n.authorized {
			granted, err := notify.RequestPermission(n.app)
			if err != nil || !granted {
				return "", err
			}
			n.authorized = true
		}
	}
	data := notificationData(targetForEvent(e))
	return notify.Send(n.app, notify.Message{
		Title: title, Subtitle: e.Reason.Label(), Body: e.Summary, Silent: silent, Data: string(data),
	})
}
func (n *nativeNotifier) Remove(id string) error { return notify.RemoveDelivered(n.app, id) }

func NotificationClicked(app *tango.App, d *daemon.Daemon, profile ipc.Profile, id, data string) {
	var target notificationTarget
	if json.Unmarshal([]byte(data), &target) == nil {
		routeNotification(app, d, profile, id, target)
	}
}

func routeNotification(app *tango.App, d *daemon.Daemon, profile ipc.Profile, status string, target notificationTarget) {
	if status != "" {
		_ = notify.RemoveDelivered(app, status)
	}
	if target.Session == "" {
		if err := openExternalTerminal(target.TerminalHost); err != nil {
			log.Printf("打开外部终端: %v", err)
		}
		return
	}
	session, tab, pane := d.OpenAttention(target.Session, target.Tab, target.Pane, target.Sequence)
	args := append(windowArgs(profile, session), "--notification")
	if tab != "" {
		args = append(args, "--tab", tab)
	}
	if pane != "" {
		args = append(args, "--pane", pane)
	}
	if err := appctl.LaunchMain(args...); err != nil {
		log.Printf("打开通知窗口: %v", err)
	}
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

func attentionBrandAgent(state model.State, session *model.Session, event model.AttentionEvent) agent.ID {
	if tab := session.Tab(event.TabID); tab != nil && tab.Kind == model.ChatTab {
		return state.Conversations[tab.ConversationID].Key.AgentID
	}
	if pane := session.Pane(event.PaneID); pane != nil {
		return pane.BrandAgent()
	}
	return ""
}
