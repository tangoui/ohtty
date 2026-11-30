package window

import (
	"context"
	"errors"
	"log"
	"maps"
	"os"
	"runtime"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/tangoui/ohssh/internal/client"
	"github.com/tangoui/ohssh/internal/hookconfig"
	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/theme"
	"github.com/tangoui/tango/uihost"
)

type Manager struct {
	app               *tango.App
	profile           ipc.Profile
	launch            func() error
	windows           []*Window
	active            *Window
	sidebarWidth      float32
	sidebar           windowSettings
	requestPermission func()
}

func (m *Manager) OnRequestPermission(fn func()) { m.requestPermission = fn }

func NewManager(app *tango.App, profile ipc.Profile, launch func() error) *Manager {
	settings := readWindowSettings(profile)
	return &Manager{app: app, profile: profile, launch: launch, sidebarWidth: float32(settings.SidebarWidth), sidebar: settings}
}

func (m *Manager) Open(session string, newWindow bool, appearance string) {
	m.OpenTarget(session, "", newWindow, appearance, false)
}

func (m *Manager) OpenTarget(session, pane string, newWindow bool, appearance string, settings bool) {
	if !newWindow && m.active != nil {
		w := m.active
		if session != "" {
			w.showSession(session)
			if w.target == "" {
				w.showPane(pane)
			} else {
				w.targetPane = pane
			}
		}
		if settings {
			w.openSettings()
		}
		if os.Getenv("TANGO_LAUNCH_BACKGROUND") != "1" {
			w.surface.Show()
			w.surface.Focus()
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &Window{
		manager: m, ctx: ctx, cancel: cancel, target: session, terms: make(map[string]*paneView),
		connection: "连接中", reconnect: make(chan struct{}, 1),
	}
	w.home, _ = os.UserHomeDir()
	w.sidebarWidth = m.sidebarWidth
	w.sidebarCollapsed = m.sidebar.SidebarCollapsed
	w.collapsedGroups = maps.Clone(m.sidebar.CollapsedGroups)
	for slices.ContainsFunc(m.windows, func(other *Window) bool { return other.slot == w.slot }) {
		w.slot++
	}
	saved, found := m.sidebar.Workspaces[w.slot]
	w.tabs = sessionTabs{ids: slices.Clone(saved.Tabs), active: saved.Active}
	w.tabsInitialized = found || w.slot > 0
	w.expanded = maps.Clone(saved.Expanded)
	w.targetPane = pane
	w.settingsOpen = settings
	options := ui.RunnerOptions{}
	switch appearance {
	case "light":
		options.Theme = theme.AntDesign()
	case "dark":
		options.Theme = theme.AntDesign(theme.Dark())
	}
	runner, surface, err := uihost.Open(m.app, uihost.Options{Surface: tango.SurfaceOptions{
		Title: "ohssh", Width: 1140, Height: 720, MinWidth: 900, MinHeight: 510, Resizable: true, Centered: true,
		Appearance: windowAppearance(),
	}}, w.page, options)
	if err != nil {
		cancel()
		log.Printf("打开窗口 %v", err)
		return
	}
	w.runner, w.surface = runner, surface
	m.windows = append(m.windows, w)
	m.active = w
	surface.OnFocused(func() {
		m.active = w
		w.inputFocused = true
		w.focusPending = true
		w.invalidate()
	})
	surface.OnBlurred(func() {
		w.inputFocused = false
		for _, pane := range w.terms {
			pane.source.setFocused(false)
		}
		w.invalidate()
	})
	surface.OnClosed(func() {
		w.cancel()
		w.dropPanes()
		for i, existing := range m.windows {
			if existing == w {
				m.windows = append(m.windows[:i], m.windows[i+1:]...)
				break
			}
		}
		if m.active == w {
			m.active = nil
			if len(m.windows) > 0 {
				m.active = m.windows[len(m.windows)-1]
			}
		}
	})
	w.shortcuts()
	go w.connect()
}

type Window struct {
	manager                        *Manager
	runner                         *ui.Runner
	surface                        *tango.Surface
	ctx                            context.Context
	cancel                         context.CancelFunc
	client                         *client.Client
	known                          bool
	state                          model.State
	target                         string
	view                           selection
	search                         string
	searchFocus                    bool
	focusPending                   bool
	inputFocused                   bool
	terms                          map[string]*paneView
	connection, problem            string
	reconnect                      chan struct{}
	busy                           bool
	newSession                     bool
	dir, kind, custom, createError string
	home, branchDir, branch        string
	sidebarWidth                   float32
	sidebarCollapsed               bool
	collapsedGroups                map[string]bool
	activities                     map[string]activityState
	attention                      model.Attention
	targetPane                     string
	settingsOpen                   bool
	notificationSettings           model.NotificationSettings
	defaultDir                     string
	hookChanges                    []hookconfig.Change
	hookDiff                       string
	settingsError                  string
	hookPreview                    bool
	hookRisk                       bool
	renameID, renameName           string
	renameFocus                    bool
	createName                     string
	closeSession                   bool
	closeID                        string
	slot                           int
	tabs                           sessionTabs
	tabsInitialized                bool
	expanded                       map[string]bool
	locateSession                  string
	branches                       map[string]string
	branchPending                  map[string]bool
	tabDrag                        tabDrag
	tabScrollActive                bool
}

func windowAppearance() tango.Appearance {
	if runtime.GOOS == "darwin" {
		return tango.Appearance{TitleBar: tango.TitleBarHidden}
	}
	return tango.Appearance{}
}

func (w *Window) showPane(pane string) {
	session := w.state.Session(w.view.session)
	if pane == "" {
		return
	}
	if session == nil {
		w.targetPane = pane
		return
	}
	if session.Pane(pane) != nil {
		w.setPane(pane)
	}
	w.targetPane = ""
}

func (w *Window) invalidate() {
	if w.runner != nil {
		w.runner.Invalidate()
	}
}

func (w *Window) post(fn func()) {
	w.manager.app.Post(func() {
		if w.ctx.Err() == nil {
			fn()
			w.invalidate()
		}
	})
}

func (w *Window) connect() {
	autoLaunch := true
	backoff := 100 * time.Millisecond
	for w.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(w.ctx, 700*time.Millisecond)
		remote, err := client.Dial(ctx, w.manager.profile)
		cancel()
		if err == nil {
			ctx, cancel = context.WithTimeout(w.ctx, 3*time.Second)
			var result ipc.Result
			err = remote.Call(ctx, ipc.Control{Op: "list"}, &result)
			cancel()
			if err == nil && result.State != nil {
				attention := result.State.Attention
				if remote.Welcome.Capabilities&ipc.AttentionV1 != 0 {
					var synced ipc.Result
					syncCtx, stop := context.WithTimeout(w.ctx, time.Second)
					if remote.Call(syncCtx, ipc.Control{Op: "attentionSync"}, &synced) == nil && synced.Attention != nil {
						attention = *synced.Attention
					}
					stop()
				}
				backoff = 100 * time.Millisecond
				autoLaunch = false
				w.post(func() {
					if w.client != remote {
						w.known = false
						w.attention = model.Attention{}
					}
					w.client = remote
					w.connection = "运行中"
					w.update(*result.State)
					w.updateAttention(attention)
					if w.settingsOpen {
						w.openSettings()
					}
				})
				wait := true
				for wait {
					select {
					case alerts := <-remote.Attention():
						w.post(func() {
							if w.client == remote {
								w.updateAttention(alerts)
							}
						})
						syncCtx, stop := context.WithTimeout(w.ctx, time.Second)
						_ = remote.Call(syncCtx, ipc.Control{Op: "attentionAck", Sequence: alerts.Sequence}, nil)
						stop()
					case state := <-remote.Changes():
						w.post(func() {
							if w.client == remote {
								w.update(state)
							}
						})
					case <-remote.Done():
						wait = false
					case <-w.ctx.Done():
						wait = false
					}
				}
				remote.Close()
				w.post(func() {
					if w.client == remote {
						w.client = nil
						w.connection = "重连中"
						w.syncPanes()
					}
				})
			} else {
				remote.Close()
			}
		} else {
			if errors.Is(err, ipc.ErrVersion) {
				autoLaunch = false
				w.post(func() { w.connection = "版本不兼容" })
			} else if autoLaunch && missingDaemon(err) {
				autoLaunch = false
				if launchErr := w.manager.launch(); launchErr != nil {
					w.post(func() { w.connection = "启动失败"; w.problem = launchErr.Error() })
				}
			} else if !missingDaemon(err) && w.ctx.Err() == nil {
				w.post(func() { w.connection = "连接失败"; w.problem = err.Error() })
			}
		}
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
			backoff = min(2*backoff, 2*time.Second)
		case <-w.reconnect:
			autoLaunch = true
			backoff = 100 * time.Millisecond
		case <-w.ctx.Done():
		}
		timer.Stop()
	}
}

func missingDaemon(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) ||
		(runtime.GOOS == "windows" && errors.Is(err, context.DeadlineExceeded))
}

func (w *Window) update(state model.State) {
	if w.known && state.Revision < w.state.Revision {
		return
	}
	previous := w.view.pane
	w.state, w.known = state, true
	w.updateAttention(state.Attention)
	previousTab, previousCount := w.tabs.active, len(w.tabs.ids)
	w.tabs.reconcile(state.Sessions)
	initialize := !w.tabsInitialized && len(state.Sessions) > 0
	if initialize {
		w.tabsInitialized = true
		if w.target == "" {
			w.tabs.open(state.Sessions[0].ID)
		}
	}
	if w.target != "" {
		if w.state.Session(w.target) != nil {
			w.tabs.open(w.target)
			w.target = ""
		}
	}
	w.view.selectSession(w.tabs.active)
	if w.tabs.active != "" {
		w.view.update(w.state.Sessions)
	}
	if w.targetPane != "" {
		w.showPane(w.targetPane)
	}
	if w.view.pane != previous {
		w.focusPending = true
	}
	if initialize || previousTab != w.tabs.active || previousCount != len(w.tabs.ids) {
		w.tabScrollActive = true
		w.persistSidebar()
	}
	w.refreshBranch()
	w.readSidebarBranches(state.Sessions)
	w.syncPanes()
}

func (w *Window) updateAttention(attention model.Attention) {
	if attention.Revision >= w.attention.Revision {
		w.attention = attention
	}
}

func (w *Window) showSession(id string) {
	if w.state.Session(id) == nil {
		w.target = id
		return
	}
	w.target = ""
	w.tabs.open(id)
	w.tabsInitialized = true
	w.tabScrollActive = true
	w.view.selectSession(id)
	w.view.update(w.state.Sessions)
	w.refreshBranch()
	w.focusPending = true
	w.syncPanes()
	w.invalidate()
	w.persistSidebar()
}

func (w *Window) refreshBranch() {
	session := w.state.Session(w.view.session)
	if session == nil {
		w.branchDir, w.branch = "", ""
		return
	}
	dir := session.Dir
	if dir == w.branchDir || w.ctx == nil {
		return
	}
	w.branchDir, w.branch = dir, ""
	go func() {
		branch := readBranch(dir)
		w.post(func() {
			if w.branchDir == dir {
				w.branch = branch
			}
		})
	}()
}

func (w *Window) call(request ipc.Control, done func(ipc.Result)) {
	if w.client == nil || w.busy {
		return
	}
	remote := w.client
	revision := w.state.Revision
	request.Revision = &revision
	w.busy = true
	w.problem = ""
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 8*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, request, &result)
		w.post(func() {
			w.busy = false
			if err != nil {
				w.problem = err.Error()
				if request.Op == "create" {
					w.newSession = true
					w.createError = err.Error()
				}
				return
			}
			if w.client != remote {
				return
			}
			if result.State != nil {
				w.update(*result.State)
			}
			if done != nil {
				done(result)
			}
		})
	}()
}

func (w *Window) split(direction model.Direction) {
	if w.view.pane == "" || w.view.maximized != "" {
		return
	}
	w.call(ipc.Control{Op: "split", SessionID: w.view.session, PaneID: w.view.pane, Direction: direction}, func(r ipc.Result) {
		w.setPane(r.PaneID)
	})
}

func (w *Window) setPane(pane string) {
	w.view.pane = pane
	if w.view.maximized != "" {
		w.view.maximized = pane
	}
	w.focusPending = true
	w.invalidate()
}

func (w *Window) number(n int) {
	if s := w.state.Session(w.view.session); s != nil {
		leaves := s.Root.Leaves()
		if n < len(leaves) {
			w.setPane(leaves[n])
		}
	}
}

func (w *Window) shortcuts() {
	bind := func(key string, action func()) {
		if _, err := uihost.Shortcut(w.surface, key, func() {
			w.manager.app.Post(func() {
				if w.ctx.Err() == nil {
					action()
					w.invalidate()
				}
			})
		}); err != nil {
			log.Printf("shortcut %s: %v", key, err)
		}
	}
	bind("CmdOrCtrl+N", w.openCreate)
	if runtime.GOOS == "darwin" {
		bind("Cmd+Q", w.manager.app.Quit)
	}
	bind("CmdOrCtrl+Shift+N", func() { w.manager.Open(w.view.session, true, "") })
	bind("CmdOrCtrl+B", w.toggleSidebar)
	bind("CmdOrCtrl+K", func() {
		if w.sidebarCollapsed {
			w.toggleSidebar()
		}
		w.searchFocus = true
	})
	bind("CmdOrCtrl+D", func() { w.split(model.Across) })
	bind("CmdOrCtrl+Shift+D", func() { w.split(model.Down) })
	bind("CmdOrCtrl+Alt+Left", func() { w.view.move(w.state.Session(w.view.session), -1); w.setPane(w.view.pane) })
	bind("CmdOrCtrl+Alt+Right", func() { w.view.move(w.state.Session(w.view.session), 1); w.setPane(w.view.pane) })
	bind("CmdOrCtrl+Shift+Enter", w.view.toggleMax)
	for i := range 9 {
		bind("CmdOrCtrl+"+strconv.Itoa(i+1), func() { w.tabNumber(i) })
		bind("CmdOrCtrl+Alt+"+strconv.Itoa(i+1), func() { w.number(i) })
	}
	bind("CmdOrCtrl+Shift+[", func() { w.cycleTab(-1) })
	bind("CmdOrCtrl+Shift+]", func() { w.cycleTab(1) })
	bind("CmdOrCtrl+W", w.closeCurrentPane)
	bind("CmdOrCtrl+Shift+W", func() { w.closeTab(w.tabs.active) })
}
