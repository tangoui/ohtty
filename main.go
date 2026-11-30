package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/tangoui/ohssh/internal/agenthook"
	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/window"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/sys/menu"
	"github.com/tangoui/tango/sys/notify"
	"github.com/tangoui/tango/sys/single"
)

const (
	appName = "ohssh"
	appID   = "com.ohssh.desktop"
	helper  = "daemon"
)

type launch struct {
	profile           ipc.Profile
	daemon, newWindow bool
	session           string
	pane              string
	settings          bool
	permission        bool
	appearance        string
}

func parseLaunch(args []string, executable string) (launch, error) {
	l := launch{daemon: filepath.Base(executable) == helper && filepath.Base(filepath.Dir(executable)) == "MacOS"}
	if len(args) > 0 && (args[0] == helper || args[0] == "window") {
		l.daemon = args[0] == helper
		args = args[1:]
	}
	flags := flag.NewFlagSet(appName, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("data-dir", "", "")
	flags.StringVar(&l.session, "session", "", "")
	flags.StringVar(&l.pane, "pane", "", "")
	flags.BoolVar(&l.settings, "settings", false, "")
	flags.BoolVar(&l.permission, "notification-permission", false, "")
	flags.BoolVar(&l.newWindow, "new-window", false, "")
	flags.StringVar(&l.appearance, "appearance", "", "")
	flags.Bool("tango-login", false, "")
	if err := flags.Parse(args); err != nil {
		return launch{}, err
	}
	if flags.NArg() != 0 {
		return launch{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if l.appearance != "" && l.appearance != "light" && l.appearance != "dark" {
		return launch{}, fmt.Errorf("unknown appearance %q", l.appearance)
	}
	profile, err := ipc.NewProfile(*root)
	l.profile = profile
	return l, err
}

func roleArgs(role string, profile ipc.Profile) []string {
	args := []string{role}
	if profile.Scope != "" {
		args = append(args, "--data-dir", profile.Root)
	}
	return args
}

func windowArgs(profile ipc.Profile, session string) []string {
	args := roleArgs("window", profile)
	if session != "" {
		args = append(args, "--session", session)
	}
	return args
}

func run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cfg, err := parseLaunch(os.Args[1:], exe)
	if err != nil {
		return err
	}
	role := "window"
	if cfg.daemon {
		role = helper
	}
	log.SetPrefix(appName + " " + role + ": ")
	quit := !cfg.daemon
	app := tango.New(tango.Options{Name: appName, ID: appID, QuitOnLastClose: &quit, StartAccessory: cfg.daemon})
	key := appID + "." + role
	if cfg.profile.Scope != "" {
		key += "." + cfg.profile.Scope
	}
	var openWindow func(launch)
	primary, err := single.Claim(app, single.Options{
		Key: key, NoFocus: true,
		OnSecondInstance: func(args []string, _ string) {
			incoming, err := parseLaunch(args, exe)
			if err == nil && cfg.daemon && incoming.permission && incoming.profile == cfg.profile {
				go func() { _, _ = notify.RequestPermission(app) }()
			}
			if err == nil && openWindow != nil && incoming.profile == cfg.profile {
				openWindow(incoming)
			}
		},
	})
	if err != nil || !primary {
		return err
	}
	if cfg.daemon {
		app.OnReady(func() {
			if err := runDaemon(app, cfg.profile); err != nil {
				log.Printf("%v", err)
				app.Quit()
			}
			if cfg.permission {
				go func() { _, _ = notify.RequestPermission(app) }()
			}
		})
	} else {
		manager := window.NewManager(app, cfg.profile, func() error { return appctl.LaunchHelper(helper, roleArgs(helper, cfg.profile)...) })
		manager.OnRequestPermission(func() {
			_ = appctl.LaunchHelper(helper, append(roleArgs(helper, cfg.profile), "--notification-permission")...)
		})
		openWindow = func(l launch) { manager.OpenTarget(l.session, l.pane, l.newWindow, l.appearance, l.settings) }
		app.OnReady(func() {
			m := menu.New()
			section := m.Submenu(appName)
			item := section.Add("退出 "+appName, app.Quit)
			item.Accelerator = "CmdOrCtrl+Q"
			if err := menu.SetAppMenu(app, m); err != nil {
				log.Printf("window menu: %v", err)
			}
			openWindow(cfg)
		})
	}
	return app.Run()
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "notify":
			agenthook.Run(os.Args[2:], os.Stdin, os.Getenv)
			return
		case "notify-chain":
			os.Exit(notifyChain(os.Args[2:]))
		}
	}
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
