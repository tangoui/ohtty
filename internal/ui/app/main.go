package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/acp"
	"github.com/tangoui/ohtty/internal/core/agenthook"
	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/update"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/ohtty/internal/ui/migrate"
	"github.com/tangoui/ohtty/internal/ui/window"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/sys/menu"
	"github.com/tangoui/tango/sys/notify"
	"github.com/tangoui/tango/sys/single"
)

const (
	appName   = "ohtty"
	appID     = "com.ohtty.desktop"
	helper    = "daemon"
	helperApp = "ohtty"
)

type launch struct {
	profile           ipc.Profile
	daemon, newWindow bool
	session           string
	pane, tab         string
	notification      bool
	settings          bool
	permission        bool
	appearance        string
	startupStatus     string
	updateReady       string
}

func parseLaunch(args []string, executable string) (launch, error) {
	l := launch{daemon: isHelperExecutable(executable)}
	if len(args) > 0 && (args[0] == helper || args[0] == "window") {
		l.daemon = args[0] == helper
		args = args[1:]
	}
	flags := flag.NewFlagSet(appName, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("data-dir", "", "")
	flags.StringVar(&l.session, "session", "", "")
	flags.StringVar(&l.pane, "pane", "", "")
	flags.StringVar(&l.tab, "tab", "", "")
	flags.BoolVar(&l.notification, "notification", false, "")
	flags.BoolVar(&l.settings, "settings", false, "")
	flags.BoolVar(&l.permission, "notification-permission", false, "")
	flags.BoolVar(&l.newWindow, "new-window", false, "")
	flags.StringVar(&l.appearance, "appearance", "", "")
	flags.StringVar(&l.startupStatus, "startup-status", "", "")
	flags.StringVar(&l.updateReady, "update-ready", "", "")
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

func isHelperExecutable(executable string) bool {
	macos := filepath.Dir(executable)
	contents := filepath.Dir(macos)
	bundle := filepath.Dir(contents)
	if filepath.Base(macos) != "MacOS" || filepath.Base(contents) != "Contents" || filepath.Base(filepath.Dir(bundle)) != "Helpers" {
		return false
	}
	name := filepath.Base(executable)
	return (name == helper || name == helperApp) && filepath.Base(bundle) == name+".app"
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

func shouldClaimSingleInstance(daemon bool, devRole string) bool {
	return daemon || !tangoDevBuild || devRole != "worker"
}

// usesAppMenu reports whether goos shows the application menu in a shared
// menu bar. Elsewhere Tango attaches it to every window, and its Ctrl+Q
// would take the key from terminal programs; the tray offers Quit there.
func usesAppMenu(goos string) bool {
	return goos == "darwin"
}

func run() (runErr error) {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	bundle, version := update.Installation(exe)
	if tangoDevBuild || os.Getenv("TANGO_DEV_ROLE") != "" {
		bundle, version = "", "dev"
	}
	cfg, err := parseLaunch(os.Args[1:], exe)
	if err != nil {
		return err
	}
	if cfg.daemon {
		defer func() { reportDaemonStartupError(cfg.startupStatus, runErr) }()
		cfg.profile, err = ipc.MigrateProfile(cfg.profile, migrate.StopLegacyDaemon)
		if err != nil {
			return err
		}
	}
	role := "window"
	if cfg.daemon {
		role = helper
	}
	log.SetPrefix(appName + " " + role + ": ")
	quit := !cfg.daemon
	app := tango.New(tango.Options{Name: appName, ID: appID, QuitOnLastClose: &quit, StartAccessory: cfg.daemon})
	var permission *notificationAuthorization
	if cfg.daemon {
		permission = newNotificationAuthorization(app, cfg.profile.Root)
	}
	requestNotifications := func() {
		if permission != nil {
			_ = permission.requestUndetermined(true)
		} else {
			_, _ = notify.RequestPermission(app)
		}
	}
	key := appID + "." + role
	if cfg.profile.Scope != "" {
		key += "." + cfg.profile.Scope
	}
	var openWindow func(launch)
	if shouldClaimSingleInstance(cfg.daemon, os.Getenv("TANGO_DEV_ROLE")) {
		primary, err := single.Claim(app, single.Options{
			Key: key, NoFocus: true,
			OnSecondInstance: func(args []string, _ string) {
				incoming, err := parseLaunch(args, exe)
				if err == nil && cfg.daemon && incoming.permission && incoming.profile == cfg.profile {
					go requestNotifications()
				}
				if err == nil && openWindow != nil && incoming.profile == cfg.profile {
					openWindow(incoming)
				}
			},
		})
		if err != nil || !primary {
			return err
		}
	}
	if cfg.daemon {
		app.OnReady(func() {
			if err := runDaemon(app, cfg.profile, version, permission); err != nil {
				log.Printf("%v", err)
				reportDaemonStartupError(cfg.startupStatus, err)
				app.Quit()
				return
			}
			if cfg.permission {
				go requestNotifications()
			}
		})
	} else {
		manager := window.NewManager(app, cfg.profile, func(ctx context.Context) error {
			return startDaemon(ctx, exe, cfg.profile)
		})
		manager.SetVersion(version)
		if cfg.updateReady != "" {
			manager.OnConnected(func() {
				if err := update.MarkWindowReady(cfg.updateReady, version); err != nil {
					log.Printf("update readiness: %v", err)
				}
			})
		}
		manager.OnLaunchForRestart(func() error {
			return appctl.LaunchHelper(helperApp, roleArgs(helper, cfg.profile)...)
		})
		manager.OnRequestPermission(func() {
			_ = appctl.LaunchHelper(helperApp, append(roleArgs(helper, cfg.profile), "--notification-permission")...)
		})
		openWindow = func(l launch) {
			manager.OpenTarget(l.session, l.tab, l.pane, l.newWindow, l.appearance, l.settings, l.notification)
		}
		app.OnReady(func() {
			controller := update.NewController(bundle, version, cfg.profile, manager.UpdateChanged, manager.QuitForUpdate)
			if controller != nil {
				manager.SetUpdater(controller)
				stopWake := update.OnWake(controller.Wake)
				app.OnLifecycle(func(state tango.Lifecycle) {
					if state == tango.Terminating {
						stopWake()
						controller.Close()
					}
				})
			}
			if usesAppMenu(runtime.GOOS) {
				m := menu.New()
				section := m.Submenu(appName)
				section.Role(menu.Quit)
				if err := menu.SetAppMenu(app, m); err != nil {
					log.Printf("window menu: %v", err)
				}
			}
			openWindow(cfg)
			// macOS draws the Dock badge only for an app allowed to badge,
			// and so far only the daemon's bundle asked. Ask once for this
			// bundle too, as the daemon does.
			if badge := newNotificationAuthorization(app, cfg.profile.Root); badge != nil {
				_ = badge.requestUndetermined(false)
			}
		})
	}
	return app.Run()
}

func Main() {
	host := notificationHookHost(os.Args)
	if err := envscrub.ScrubProcess(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "git-write-helper":
			if len(os.Args) != 2 {
				os.Exit(2)
			}
			if err := daemon.RunGitWriteHelper(context.Background(), os.Stdin, os.Stdout); err != nil {
				log.Print(err)
				os.Exit(1)
			}
			return
		case "apply-update":
			if err := update.RunInstaller(os.Args[2:]); err != nil {
				log.Print(err)
				os.Exit(1)
			}
			return
		case "mcp", "ctl":
			os.Exit(runAI(os.Args[1], os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "exec-clean":
			if len(os.Args) < 3 {
				os.Exit(2)
			}
			os.Exit(invokeOriginal(os.Args[2:]))
		case "hooks":
			if err := migrate.Hooks(os.Args[2:]); err != nil {
				log.Print(err)
				os.Exit(1)
			}
			return
		case "wait-daemon":
			if err := waitDaemon(os.Args[2:]); err != nil {
				log.Print(err)
				os.Exit(1)
			}
			return
		case "install-compat":
			if err := migrate.InstallCompat(os.Args[2:]); err != nil {
				log.Print(err)
				os.Exit(1)
			}
			return
		case "chat-host":
			if err := daemon.RunChatHost(os.Args[2:], os.Stdin); err != nil {
				if errors.Is(err, acp.ErrAuthenticationRequired) {
					os.Exit(daemon.ChatHostAuthRequiredExit)
				}
				log.Print(err)
				os.Exit(1)
			}
			return
		case "ai-tool-uninstall":
			if err := agent.RunToolUninstall(os.Args[2:]); err != nil {
				log.Print(err)
				os.Exit(1)
			}
			return
		case "export-terminal-history":
			exe, _ := os.Executable()
			cfg, err := parseLaunch(os.Args[2:], exe)
			if err == nil {
				var count int
				count, err = daemon.ExportLegacyHistory(context.Background(), cfg.profile)
				fmt.Printf("已导出 %d 个分屏的终端历史\n", count)
			}
			if err != nil {
				log.Print(err)
				os.Exit(1)
			}
			return
		case "pty-host":
			if err := daemon.RunPTYHost(os.Args[2:], os.Stdin); err != nil {
				os.Exit(1)
			}
			return
		case "notify":
			if len(os.Args) == 5 && os.Args[3] == "--test" {
				if err := agenthook.RunTestNotification(os.Args[2], os.Args[4], os.LookupEnv); err != nil {
					log.Print(err)
					os.Exit(1)
				}
				return
			}
			agenthook.Run(os.Args[2:], os.Stdin, os.LookupEnv, host)
			return
		case "notify-launch":
			// notify from a per-launch hook. Codex on Windows runs its hook
			// commands in PowerShell or cmd, which set no variable alike.
			agenthook.Run(os.Args[2:], os.Stdin, func(key string) (string, bool) {
				if key == "OHTTY_HOOK_SOURCE" {
					return "launch", true
				}
				return os.LookupEnv(key)
			}, host)
			return
		case "notify-chain":
			os.Exit(notifyChain(os.Args[2:], host))
		}
	}
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func waitDaemon(args []string) error {
	cfg, err := parseLaunch(args, "")
	if err != nil {
		return err
	}
	return migrate.WaitDaemon(cfg.profile)
}
