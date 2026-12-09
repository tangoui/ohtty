package app

import (
	"encoding/json"
	"log"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/sys/notify"
)

type notificationTarget struct {
	Session, Pane string
	Tab           string `json:",omitempty"`
	Sequence      uint64
	Test          bool               `json:",omitempty"`
	TerminalHost  model.TerminalHost `json:",omitzero"`
}

func targetForEvent(e model.AttentionEvent) notificationTarget {
	pane := e.PaneID
	if pane == e.TabID {
		pane = ""
	}
	return notificationTarget{Session: e.SessionID, Pane: pane, Tab: e.TabID, Sequence: e.Sequence, Test: e.Test, TerminalHost: e.TerminalHost}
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
	permission *notificationAuthorization
	send       func(notify.Message) (string, error)
	authorized bool
}

func (n *nativeNotifier) Send(title, subtitle string, e model.AttentionEvent, silent bool) (string, error) {
	if p := n.permission; p != nil {
		status := p.currentStatus()
		if status != permissions.Allowed {
			n.authorized = false
			if status == permissions.Undetermined {
				_ = p.requestUndetermined(false)
			}
			return "", nil
		}
		if !n.authorized {
			// Refresh Tango's authorization cache after a grant in System Settings.
			granted, err := p.request()
			if err != nil || !granted {
				return "", err
			}
			n.authorized = true
		}
	}
	data := notificationData(targetForEvent(e))
	return n.send(notify.Message{
		Title: title, Subtitle: subtitle, Body: e.Summary, Silent: silent, Data: string(data),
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
		if target.Test {
			d.ReadStandaloneHookTest(target.Sequence)
			openPane(profile, "", "", true)
			return
		}
		if err := openExternalTerminal(target.TerminalHost); err != nil {
			log.Printf("open external terminal: %v", err)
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
		log.Printf("open notification window: %v", err)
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
		log.Printf("open window: %v", err)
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
