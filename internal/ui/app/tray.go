package app

import (
	"context"
	_ "embed"
	"encoding/xml"
	"errors"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/ohtty/internal/ui/migrate"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/sys/autostart"
	"github.com/tangoui/tango/sys/dialog"
	"github.com/tangoui/tango/sys/menu"
	"github.com/tangoui/tango/sys/notify"
	"github.com/tangoui/tango/sys/theme"
	"github.com/tangoui/tango/sys/tray"
)

func runDaemon(app *tango.App, profile ipc.Profile, version string, permission *notificationAuthorization) error {
	listener, err := ipc.Listen(profile)
	if err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(profile.Root, "state.json"))
	if err != nil {
		listener.Close()
		return err
	}
	service, err := daemon.OpenHosted(db, profile)
	if err != nil {
		listener.Close()
		return err
	}
	service.SetVersion(version)
	service.SetAILocationHandler(func(session, tab, pane string) error {
		args := windowArgs(profile, session)
		if tab != "" {
			args = append(args, "--tab", tab)
		}
		if pane != "" {
			args = append(args, "--pane", pane)
		}
		return appctl.LaunchMain(args...)
	})
	bundle, _ := appctl.HelperBundlePath(helperApp)
	login := loginItem(bundle)
	// Scoped profiles must never change the production login item.
	if profile.Scope != "" || bundle == "" {
		login = autostart.Options{}
	}
	notifier := &nativeNotifier{app: app, permission: permission, send: func(message notify.Message) (string, error) {
		return notify.Send(app, message)
	}}
	if permission != nil {
		configurePermissions(service, permission, bundle, login)
	}
	notify.OnClickWithData(app, func(id, data string) {
		go NotificationClicked(app, service, profile, id, data)
	})
	go service.RunNotifications(notifier)
	go func() {
		if err := service.Serve(listener); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("IPC: %v", err)
			app.Post(app.Quit)
		}
	}()
	status, err := tray.New(app, tray.Options{Icon: trayIcon, Template: true, Tooltip: appName})
	if err != nil {
		log.Printf("tray: %v", err)
	}
	applyLogin := func(enabled bool) error {
		if login.ID == "" {
			return nil
		}
		if enabled {
			if loginTargetsHelper(login) {
				return nil
			}
			return autostart.Enable(login)
		}
		return autostart.Disable(login)
	}
	quit := func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			if err := service.ShutdownAll(ctx); err != nil {
				log.Printf("exit: %v", err)
			}
			app.Post(app.Quit)
		}()
	}
	app.OnLifecycle(func(state tango.Lifecycle) {
		if state == tango.Terminating {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			if err := service.Shutdown(ctx); err != nil {
				log.Printf("shutdown: %v", err)
			}
		}
	})
	systemTheme, _ := theme.System(app)
	shownCount := 0
	updateMenu := func(state model.State) {
		if status == nil {
			return
		}
		language := i18n.Resolve(state.Settings.Language)
		t := func(key string, args ...any) string { return i18n.T(language, key, args...) }
		m := menu.New()
		unread := state.Attention.Unread()
		count := ""
		if len(unread) > 0 {
			count = strconv.Itoa(len(unread))
		}
		// The macOS menu bar shows the count beside the icon; other trays
		// draw it on the icon and name it in the tooltip.
		status.SetTitle(count)
		if len(unread) != shownCount {
			shownCount = len(unread)
			tooltip := appName
			if shownCount > 0 {
				tooltip += " · " + t("tray.requiresAttention", "count", count)
			}
			status.SetTooltip(tooltip)
			if runtime.GOOS != "darwin" {
				status.SetIcon(trayIconWithCount(trayIcon, shownCount), true)
			}
		}
		if len(unread) > 0 {
			m.Add(t("tray.requiresAttention", "count", count), nil).SetDisabled(true)
			for _, event := range unread {
				session := state.Session(event.SessionID)
				if session == nil {
					continue
				}
				item := m.Add(session.Name+" · "+event.Reason.LabelFor(language), func() {
					go routeNotification(app, service, profile, "", targetForEvent(event))
				})
				if id := attentionBrandAgent(state, session, event); id != "" {
					item.SetIcon(agent.Icon(id).MenuPNG(systemTheme.Dark))
				}
			}
			m.Separator()
		}
		open := func(id string) {
			go func() {
				if err := appctl.LaunchMain(windowArgs(profile, id)...); err != nil {
					log.Printf("open window: %v", err)
				}
			}()
		}
		if len(state.Sessions) > 0 {
			m.Add(t("tray.localSessions"), nil).SetDisabled(true)
			for _, s := range state.Sessions {
				m.Add(s.Name, func() { open(s.ID) })
			}
			m.Separator()
		}
		m.Add(t("tray.openWindow"), func() { open("") })
		var check *menu.Item
		check = m.Check(t("tray.launchAtLogin"), state.Settings.StartAtLogin, func() {
			enabled := check.IsChecked()
			go func() {
				settings := service.State().Settings
				settings.StartAtLogin = enabled
				if err := service.SetSettings(settings); err != nil {
					log.Printf("save login setting: %v", err)
					check.SetChecked(!enabled)
					app.Post(func() { _ = m.Update() })
				}
			}()
		})
		check.SetDisabled(login.ID == "")
		m.Add(t("tray.muteHour"), func() { go func() { _ = service.MuteFor(time.Hour) }() })
		m.Add(t("tray.settings"), func() { go openPane(profile, "", "", true) })
		m.Separator()
		m.Add(t("tray.quitAll"), func() {
			confirmQuit(func() (int, error) {
				return dialog.Message(app, dialog.MessageOptions{Kind: dialog.Warning, Title: t("tray.confirmQuit"), Message: t("tray.confirmQuitMessage"), Buttons: []string{t("tray.cancel"), t("tray.quit")}})
			}, quit)
		})
		if err := status.SetMenu(m); err != nil {
			log.Printf("tray menu: %v", err)
		}
	}

	theme.OnChange(app, func(next theme.Theme) {
		if systemTheme.Dark != next.Dark {
			systemTheme = next
			updateMenu(service.State())
		}
	})
	updateMenu(service.State())
	go func() {
		lastLogin := service.State().Settings.StartAtLogin
		if login.ID != "" && profile.LegacyRoot != "" {
			if err := migrate.RemoveOldLoginItem(); err != nil {
				log.Printf("remove old login item: %v", err)
			}
		}
		if err := applyLogin(lastLogin); err != nil {
			log.Printf("launch at login: %v", err)
		}
		for {
			select {
			case <-service.Changes():
				state := service.State()
				if state.Settings.StartAtLogin != lastLogin {
					lastLogin = state.Settings.StartAtLogin
					if err := applyLogin(lastLogin); err != nil {
						log.Printf("launch at login: %v", err)
					}
				}
				app.Post(func() { updateMenu(state) })
			case <-service.Done():
				app.Post(app.Quit)
				return
			}
		}
	}()
	return nil
}

func loginItem(bundle string) autostart.Options {
	return autostart.Options{ID: appID + ".daemon", Name: appName, Exec: filepath.Join(bundle, "Contents", "MacOS", helperApp), Args: []string{helper}}
}

func loginTargetsHelper(item autostart.Options) bool {
	dir := item.Dir
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		dir = filepath.Join(home, "Library", "LaunchAgents")
	}
	data, err := os.ReadFile(filepath.Join(dir, item.ID+".plist"))
	if err != nil {
		return false
	}
	var plist struct {
		Arguments []string `xml:"dict>array>string"`
	}
	if err := xml.Unmarshal(data, &plist); err != nil {
		return false
	}
	want := append([]string{item.Exec}, item.Args...)
	return slices.Equal(plist.Arguments, append(want, autostart.LoginArg))
}

func confirmQuit(dialog func() (int, error), quit func()) {
	if answer, err := dialog(); err == nil && answer == 1 {
		quit()
	}
}

//go:embed tray-icon.png
var trayIcon []byte
