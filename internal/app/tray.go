package app

import (
	"context"
	_ "embed"
	"encoding/xml"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/daemon"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/migrate"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/ohtty/internal/store"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/sys/autostart"
	"github.com/tangoui/tango/sys/dialog"
	"github.com/tangoui/tango/sys/menu"
	"github.com/tangoui/tango/sys/notify"
	"github.com/tangoui/tango/sys/theme"
	"github.com/tangoui/tango/sys/tray"
)

func runDaemon(app *tango.App, profile ipc.Profile) error {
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
	bundle, _ := appctl.HelperBundlePath(helperApp)
	login := loginItem(bundle)
	// Scoped profiles must never change the production login item.
	if profile.Scope != "" || bundle == "" {
		login = autostart.Options{}
	}
	configurePermissions(app, service, bundle, login)
	notify.OnClickWithData(app, func(id, data string) {
		go NotificationClicked(app, service, profile, id, data)
	})
	go service.RunNotifications(&nativeNotifier{app: app})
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
	updateMenu := func(state model.State) {
		if status == nil {
			return
		}
		m := menu.New()
		unread := state.Attention.Unread()
		count := ""
		if len(unread) > 0 {
			count = strconv.Itoa(len(unread))
		}
		status.SetTitle(count)
		if len(unread) > 0 {
			m.Add("需要处理 · "+count, nil).SetDisabled(true)
			for _, event := range unread {
				session := state.Session(event.SessionID)
				if session == nil {
					continue
				}
				item := m.Add(session.Name+" · "+event.Reason.Label(), func() {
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
					log.Printf("打开窗口: %v", err)
				}
			}()
		}
		if len(state.Sessions) > 0 {
			m.Add("本机会话", nil).SetDisabled(true)
			for _, s := range state.Sessions {
				m.Add(s.Name, func() { open(s.ID) })
			}
			m.Separator()
		}
		m.Add("打开窗口", func() { open("") })
		var check *menu.Item
		check = m.Check("登录时启动", state.Settings.StartAtLogin, func() {
			enabled := check.IsChecked()
			go func() {
				settings := service.State().Settings
				settings.StartAtLogin = enabled
				if err := service.SetSettings(settings); err != nil {
					log.Printf("保存登录设置: %v", err)
					check.SetChecked(!enabled)
					app.Post(func() { _ = m.Update() })
				}
			}()
		})
		check.SetDisabled(login.ID == "")
		m.Add("全部静音 1 小时", func() { go func() { _ = service.MuteFor(time.Hour) }() })
		m.Add("设置…", func() { go openPane(profile, "", "", true) })
		m.Separator()
		m.Add("彻底退出（结束所有会话）", func() {
			confirmQuit(func() (int, error) {
				return dialog.Message(app, dialog.MessageOptions{Kind: dialog.Warning, Title: "结束所有会话？", Message: "所有终端进程都将结束。会话和布局会保留。", Buttons: []string{"取消", "彻底退出"}})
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
				log.Printf("移除旧登录项: %v", err)
			}
		}
		if err := applyLogin(lastLogin); err != nil {
			log.Printf("登录时启动: %v", err)
		}
		for {
			select {
			case <-service.Changes():
				state := service.State()
				if state.Settings.StartAtLogin != lastLogin {
					lastLogin = state.Settings.StartAtLogin
					if err := applyLogin(lastLogin); err != nil {
						log.Printf("登录时启动: %v", err)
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
