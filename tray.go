package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log"
	"net"
	"path/filepath"
	"strconv"
	"time"

	"github.com/tangoui/ohssh/internal/daemon"
	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/ohssh/internal/store"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/sys/autostart"
	"github.com/tangoui/tango/sys/dialog"
	"github.com/tangoui/tango/sys/menu"
	"github.com/tangoui/tango/sys/notify"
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
	service, err := daemon.Open(db, nil)
	if err != nil {
		listener.Close()
		return err
	}
	notify.OnClickWithData(app, func(id, data string) {
		var target notificationTarget
		if json.Unmarshal([]byte(data), &target) == nil {
			go routeNotification(app, service, profile, id, target)
		}
	})
	go service.RunNotifications(nativeNotifier{app: app})
	go func() {
		if err := service.Serve(listener); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("IPC: %v", err)
			app.Post(app.Quit)
		}
	}()
	status, err := tray.New(app, tray.Options{Icon: trayPNG(), Template: true, Tooltip: appName})
	if err != nil {
		log.Printf("tray: %v", err)
	}
	bundle, _ := appctl.HelperBundlePath(helper)
	login := loginItem(bundle)
	// A test profile has its own IPC endpoint and never changes the
	// production login item.
	if profile.Scope != "" || bundle == "" {
		login = autostart.Options{}
	}
	applyLogin := func(enabled bool) error {
		if login.ID == "" {
			return nil
		}
		if enabled {
			if ok, err := autostart.IsEnabled(login); err == nil && ok {
				return nil
			}
			return autostart.Enable(login)
		}
		return autostart.Disable(login)
	}
	go func() {
		if err := applyLogin(service.State().Settings.StartAtLogin); err != nil {
			log.Printf("登录时启动: %v", err)
		}
	}()
	quit := func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			if err := service.Shutdown(ctx); err != nil {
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
				m.Add(session.Name+" · "+event.Reason.Label(), func() {
					go routeNotification(app, service, profile, "", notificationTarget{event.SessionID, event.PaneID, event.Sequence})
				})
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
				if err := applyLogin(enabled); err != nil {
					log.Printf("登录时启动: %v", err)
					check.SetChecked(!enabled)
					app.Post(func() { _ = m.Update() })
					return
				}
				settings := service.State().Settings
				settings.StartAtLogin = enabled
				if err := service.SetSettings(settings); err != nil {
					_ = applyLogin(!enabled)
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
	updateMenu(service.State())
	go func() {
		for {
			select {
			case <-service.Changes():
				state := service.State()
				app.Post(func() { updateMenu(state) })
			case <-service.Done():
				return
			}
		}
	}()
	return nil
}

func loginItem(bundle string) autostart.Options {
	return autostart.Options{ID: appID + ".daemon", Name: appName, Exec: filepath.Join(bundle, "Contents", "MacOS", helper), Args: []string{helper}}
}

func confirmQuit(dialog func() (int, error), quit func()) {
	if answer, err := dialog(); err == nil && answer == 1 {
		quit()
	}
}

func trayPNG() []byte {
	icon := image.NewNRGBA(image.Rect(0, 0, 36, 36))
	dark := color.NRGBA{A: 255}
	for y := 6; y < 30; y++ {
		for x := 3; x < 33; x++ {
			border := x < 5 || x > 30 || y < 8 || y > 27
			prompt := x >= 9 && x <= 16 && (y == 10+x-9 || y == 24-(x-9))
			cursor := y >= 22 && y <= 23 && x >= 18 && x <= 26
			if border || prompt || cursor {
				icon.SetNRGBA(x, y, dark)
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, icon)
	return b.Bytes()
}
