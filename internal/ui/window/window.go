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

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/hookconfig"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/update"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/appctl"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
	"github.com/tangoui/tango/uihost"
)

const minWindowWidth, minWindowHeight = 900, 510

const (
	connectionRunning       = "running"
	connectionConnecting    = "connecting"
	connectionReconnecting  = "reconnecting"
	connectionFailed        = "failed"
	connectionStartupFailed = "startup-failed"
	connectionIncompatible  = "incompatible"
)

type Manager struct {
	app                      *tango.App
	profile                  ipc.Profile
	launch                   func(context.Context) error
	windows                  []*Window
	active                   *Window
	attentionBadge           string
	sidebar                  windowSettings
	requestPermission        func()
	launchForRestart         func() error
	restartingForPermissions bool
	saveSidebarTimer         *time.Timer
	sidebarWriteID           uint64
	copiedFile               fileClipboard
	updater                  *update.Controller
	version                  string
	connected                func()
	language                 languagePreference
}

func (m *Manager) OnRequestPermission(fn func()) { m.requestPermission = fn }

func (m *Manager) OnLaunchForRestart(fn func() error) { m.launchForRestart = fn }

func NewManager(app *tango.App, profile ipc.Profile, launch func(context.Context) error) *Manager {
	settings := readWindowSettings(profile)
	manager := &Manager{app: app, profile: profile, launch: launch, sidebar: settings}
	if app != nil {
		i18n.SetCurrent(i18n.System)
		app.OnLifecycle(func(state tango.Lifecycle) {
			switch state {
			case tango.Terminating:
				manager.flushSidebar()
			case tango.Foreground, tango.Background:
				for _, win := range manager.windows {
					win.attentionWindowChanged(state == tango.Foreground)
				}
			}
		})
	}
	return manager
}

func (m *Manager) Open(session string, newWindow bool, appearance string) {
	m.OpenTarget(session, "", "", newWindow, appearance, false, false)
}

func (m *Manager) OpenTarget(session, tab, pane string, newWindow bool, appearance string, settings, notification bool) {
	if !newWindow && m.active != nil {
		w := m.active
		if session != "" {
			w.showSession(session)
			w.targetTab, w.targetPane, w.targetNotification = tab, pane, notification
			w.applyTarget()
		}
		if notification {
			if w.settingsOpen {
				w.closeSettings()
			}
			w.paletteOpen, w.agentPicker.open = false, false
			w.focusPending = true
			w.invalidate()
		}
		if settings {
			w.openSettings()
		}
		if os.Getenv("TANGO_LAUNCH_BACKGROUND") != "1" {
			if notification {
				w.showNotificationWindow()
			} else {
				w.surface.Show()
				w.surface.Focus()
			}
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &Window{
		manager: m, ctx: ctx, cancel: cancel, target: session, terms: make(map[string]*paneView),
		connection: connectionConnecting, reconnect: make(chan struct{}, 1),
	}
	w.home, _ = os.UserHomeDir()
	w.sidebarCollapsed = m.sidebar.SidebarCollapsed
	for slices.ContainsFunc(m.windows, func(other *Window) bool { return other.slot == w.slot }) {
		w.slot++
	}
	saved, found := m.sidebar.Workspaces[w.slot]
	w.sidebarWidth = float32(clampSidebar(saved.SidebarWidth))
	if saved.SidebarWidth == 0 {
		w.sidebarWidth = float32(m.sidebar.SidebarWidth)
	}
	w.view.session = saved.Active
	w.tabsInitialized = found || w.slot > 0
	w.expanded = maps.Clone(saved.Expanded)
	w.inspection.prefs = maps.Clone(saved.Inspection)
	w.targetTab, w.targetPane, w.targetNotification = tab, pane, notification
	w.settingsOpen = settings
	themeMode := uihost.ThemeSystem
	if appearance == "" {
		appearance = m.sidebar.Appearance
	}
	w.appearanceSetting = appearance
	w.settingsSection = generalSection
	width := 1140
	if os.Getenv("TANGO_AUTOMATION_TOKEN_FILE") != "" || os.Getenv("TANGO_E2E") != "" {
		if requested, err := strconv.Atoi(os.Getenv("OHTTY_E2E_WINDOW_WIDTH")); err == nil && requested >= minWindowWidth && requested <= 2400 {
			width = requested
		}
	}
	runner, surface, err := uihost.Open(m.app, uihost.Options{Surface: tango.SurfaceOptions{
		Title: "ohtty", Width: width, Height: 720, MinWidth: minWindowWidth, MinHeight: minWindowHeight, Resizable: true, Centered: true,
		Appearance: windowAppearance(), AcceptFiles: true,
	}, Theme: themeMode, Flavor: func(dark bool, _ *theme.Color) *theme.Theme {
		return configuredWorkspaceTheme(dark, m.sidebar.TerminalAppearance)
	}}, w.page, ui.RunnerOptions{})
	if err != nil {
		cancel()
		log.Printf("open window: %v", err)
		return
	}
	w.runner, w.surface = runner, surface
	w.minimumWindowSize = [2]int{minWindowWidth, minWindowHeight}
	uihost.AcceptDrops(runner, surface)
	if appearance != "" {
		uihost.FollowSystemTheme(w.runner, false)
		w.runner.SetTheme(configuredWorkspaceTheme(appearance == "dark", m.sidebar.TerminalAppearance))
	}
	m.windows = append(m.windows, w)
	m.active = w
	surface.OnFocused(func() {
		m.active = w
		m.refreshLanguage()
		w.paletteSync.client, w.paletteSync.panes = nil, nil
		w.attentionWindowChanged(true)
		w.focusPending = true
		w.refreshPermissionStatus()
		w.invalidate()
	})
	surface.OnBlurred(func() {
		w.notificationFocus = ""
		w.fsWatch.focused = false
		w.attentionWindowChanged(false)
	})
	surface.OnStateChanged(func(state tango.WindowState) {
		w.attentionWindowChanged(state != tango.StateMinimized)
		if state == tango.StateMinimized {
			w.fsWatch.stop()
		}
	})
	stopWatching := watchAttentionVisibility(surface, func() {
		w.attentionWindowChanged(true)
		if windowHidden(surface) {
			w.fsWatch.stop()
		}
	})
	w.attentionWindowChanged(true)
	surface.OnClose(func() bool {
		return !w.closeFileWindow(surface.Close)
	})
	surface.OnClosed(func() {
		stopWatching()
		w.hiddenTrim.cancel()
		w.cancel()
		w.fsWatch.stop()
		m.flushSidebar()
		w.inspection.closeFileGroups()
		w.inspection.reset()
		w.hookConfigPreview.close()
		w.aiMCP.files.close()
		for _, split := range w.aiInspectionViews {
			split.inspection.reset()
		}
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
		m.updateAttentionBadge()
	})
	w.shortcuts()
	if notification && os.Getenv("TANGO_LAUNCH_BACKGROUND") != "1" {
		w.showNotificationWindow()
	}
	go w.connect()
}

// A forwarded activation reaches the primary process after LaunchMain has
// opened a relay instance. Raise this specific surface in the primary.
func (w *Window) showNotificationWindow() {
	_ = appctl.Show(w.manager.app)
	if w.surface.State() == tango.StateMinimized {
		_ = w.surface.Restore()
	}
	w.surface.Show()
	w.surface.Focus()
	activateNotificationApp()
}

func tuneWindowTheme(th *theme.Theme) {
	th.TextSecondary = th.TextTertiary // shadcn muted-foreground
	th.FontWeightStrong = int(text.Medium)
	th.ButtonFontWeight = int(text.Regular)
	th.Components.Button.FontWeight = int(text.Regular)
	th.Components.Tree.NodeSelectedFontWeight = int(text.Regular)
	th.Components.Modal.TitleFontWeight = int(text.Medium)
	th.Components.Tabs.ItemColor = th.TextSecondary
	splitter := &th.Components.Splitter
	splitter.BarLineSize, splitter.SplitTriggerSize = 1, 6
	splitter.HandleColor = theme.Color{}
	splitter.BarColor = theme.Color{}
	splitter.PreviewSize = 1
	terminal := &th.Components.Terminal
	terminal.Background = workspaceCard(th)
	terminal.Foreground = theme.Hex("#3f3f46")
	if th.Dark {
		terminal.Foreground = theme.Hex("#d4d4d8")
	}
	terminal.Cursor, terminal.CursorText = terminal.Foreground, terminal.Background
	terminal.Selection = th.ItemSelectedBg
	if runtime.GOOS == "darwin" {
		if th.Dark {
			th.BgLayout = theme.Hex("#1a1a1d")
		} else {
			th.BgLayout = theme.Hex("#f3f5f7")
		}
	}
}

type Window struct {
	fileSaveAs                         *workspaceSaveAsPrompt
	fileLeave                          *fileLeavePrompt
	gitCommitAI                        model.GitCommitAISettings
	filesAIMarks                       bool
	filesAIGeneration                  uint64
	gitDrafts                          map[string]*gitCommitDraft
	updateOpen                         bool
	permissions                        permissionsView
	aiSettings                         aiSettingsState
	aiMCP                              aiMCPPreviewState
	aiWorkspace                        aiWorkspaceState
	aiInspectionViews                  map[string]*Window
	aiInspectionTab                    *model.Tab
	legacyEntry                        legacyEntrySettings
	forward                            forwardView
	sshForm                            sshEditor
	sshSettings                        sshSettingsView
	sshPanes                           map[string]*sshPaneView
	sftpAfterConnect                   string
	sftpTransfers                      map[string]int
	sftpBadgePoll                      time.Time
	manager                            *Manager
	runner                             *ui.Runner
	hiddenTrim                         hiddenTrim
	surface                            *tango.Surface
	minimumWindowSize                  [2]int
	ctx                                context.Context
	cancel                             context.CancelFunc
	client                             *client.Client
	known                              bool
	state                              model.State
	target                             string
	view                               selection
	focusPending                       bool
	inputFocused                       bool
	attentionPane                      string
	renderedAttentionPane              string
	terms                              map[string]*paneView
	terminalFocus, terminalMenuRequest string
	closePaneID                        string
	closePaneOpen                      bool
	renamePaneID, renamePaneName       string
	renamePaneFocus                    bool
	connection, connectionProblem      string
	pendingProblem                     string
	reconnect                          chan struct{}
	busy                               bool
	customOpen, customFocus            bool
	customCommand                      string
	home                               string
	sidebarWidth                       float32
	sidebarCollapsed                   bool
	sidebarPrefs                       sidebarPreferences
	sidebarRendered                    sidebarPreferences
	sidebarRenderedAnchor              sidebarPreferences
	sidebarTop                         sidebarAnchor
	sidebarRestore                     int
	activities                         map[string]activityState
	attention                          model.Attention
	attentionLoaded                    bool
	attentionToast                     model.AttentionEvent
	targetTab, targetPane              string
	targetNotification                 bool
	notificationFocus                  string
	settingsOpen                       bool
	notificationSettings               model.NotificationSettings
	saveTerminalHistory                bool
	restoreCommands                    string
	restoreExclusions                  string
	clearTerminalHistory               bool
	terminalHistoryMessage             string
	defaultDir                         string
	startAtLogin                       bool
	hookChanges                        []hookconfig.Change
	hookConfigPreview                  configPreview
	hookApplyError                     string
	settingsError                      string
	hookPage                           hookSettingsView
	hookPreview                        bool
	codexHookPreview                   ipc.Result
	codexHookPreviewOpen               bool
	agentHookMode                      model.AgentHookMode
	hookRisk                           bool
	renameID, renameName               string
	renameFocus                        bool
	dirEditID, dirEditValue            string
	dirEditFocus                       bool
	closeSession                       bool
	closeID                            string
	slot                               int
	tabs                               sessionTabs
	tabsInitialized                    bool
	expanded                           map[string]bool
	locateSession                      string
	branches                           map[string]string
	sidebarProjects                    map[string]string
	sidebarResolvedDirs                map[string]string
	gitSummaries                       map[string]gitTabSummary
	tabDrag                            tabDrag
	tabScrollActive                    bool
	tabScrollTail                      float32
	inspection                         inspectionView
	fsWatch                            fsWatchManager
	settingsSection                    string
	agentPicker                        agentPicker
	agentPickerInventory               map[string]ipc.AgentInventoryUpdate
	chats                              map[string]*chatView
	agentTools                         agentToolsView
	settingsSearch                     string
	settingsSearchFocus                bool
	appearanceSetting                  string
	appearanceView                     appearancePanel
	appearancePrefs                    terminalAppearance
	paletteSync                        terminalPaletteSync
	confirmDaemonQuit                  bool
	sessionTitles                      map[string]string
	sessionTitleSelection              selection
	tabHistory                         map[string]string
	renameTabID                        string
	renameTabName                      string
	renameTabFocus                     bool
	tabRenamePending                   ipc.Control
	closeTabIDs                        []string
	closeTabSession                    string
	closeTabFallback                   string
	closeTabsPrompt                    bool
	codexIdentification                codexIdentification
	customTab                          bool
	sidebarDrag                        sidebarDragState
	sidebarTargets                     []sidebarDropTarget
	sidebarContext                     func()
	groupRenameID                      string
	groupName                          string
	groupNameFocus                     bool
	groupCreateOpen                    bool
	groupCreateDismiss                 draftDismiss
	groupCreateName                    string
	groupCreateFor                     string
	groupDeleteOpen                    bool
	groupDeleteID                      string
	paletteOpen                        bool
	paletteAttention                   bool
	notificationCenterOpen             bool
	readScreenNotifications            map[string]activityState
	commandPaletteState                paletteState
	lastPanes                          map[string]string
	windowTitle                        string
	pageSplits                         map[string]float32
	splitResizes                       map[string]ipc.Control
	splitResizeRunning                 bool
	settingsLastEdit                   model.Settings
	newTabAction                       model.NewTabAction
	settingsPending                    *model.Settings
	settingsSaveTimer                  *time.Timer
	settingsSaving                     bool
}

// windowAppearance hides the system title bar everywhere: the title rows
// are drawn by the page (window_frame.go). Tango's macOS GPU canvases also
// require the opaque window this keeps.
func windowAppearance() tango.Appearance {
	return tango.Appearance{TitleBar: tango.TitleBarHidden}
}

func (w *Window) applyTarget() {
	if w.target != "" {
		return
	}
	tab, pane, notification := w.targetTab, w.targetPane, w.targetNotification
	w.targetTab, w.targetPane, w.targetNotification = "", "", false
	if pane != "" {
		// A pane that closed while activation was in flight falls back to
		// the session's current selection.
		w.showPane(pane)
	} else if tab != "" {
		w.selectTab(tab)
	}
	if notification {
		w.notificationFocus = w.view.pane
		if selected := w.currentTab(w.state.Session(w.view.session)); selected != nil && selected.Kind == model.ChatTab {
			w.chatView(selected.ConversationID).focusComposer = true
		}
		w.focusPending = true
	}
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
		if tab := session.TabForPane(pane); tab != nil {
			w.selectTab(tab.ID)
		}
		w.setPane(pane)
	} else if tab := session.Tab(pane); tab != nil && tab.Kind == model.ChatTab {
		w.selectTab(tab.ID)
	}
	w.targetPane = ""
}

func (w *Window) setMinimumWindowSize(width, height int) {
	size := [2]int{max(minWindowWidth, width), max(minWindowHeight, height)}
	if w.surface != nil && w.minimumWindowSize != size {
		w.minimumWindowSize = size
		_ = w.surface.SetSizeLimits(size[0], size[1], 0, 0)
	}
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

func (w *Window) reportProblem(message string) {
	w.pendingProblem = message
	w.invalidate()
}

func (w *Window) connect() {
	autoLaunch := true
	backoff := 100 * time.Millisecond
	var startup <-chan error
	stopStartup := func() {}
	defer func() { stopStartup() }()
	for w.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(w.ctx, 700*time.Millisecond)
		remote, err := client.DialWindow(ctx, w.manager.profile)
		cancel()
		if err == nil {
			ctx, cancel = context.WithTimeout(w.ctx, 3*time.Second)
			var result ipc.Result
			err = remote.Call(ctx, ipc.Control{Op: "list"}, &result)
			cancel()
			if err == nil && result.State != nil {
				stopStartup()
				startup = nil
				backoff = 100 * time.Millisecond
				autoLaunch = false
				var inventory ipc.Result
				if remote.Welcome.Capabilities&ipc.AgentInventoryV1 != 0 {
					inventoryCtx, stop := context.WithTimeout(w.ctx, time.Second)
					_ = remote.Call(inventoryCtx, ipc.Control{Op: "agentInventory", AgentProbe: true}, &inventory)
					stop()
				}
				w.post(func() {
					if w.client != remote {
						w.known = false
						w.attention = model.Attention{}
						w.attentionLoaded = false
						w.agentPickerInventory = nil
						w.agentTools.requestedAt = time.Time{}
					}
					w.client = remote
					w.connection, w.connectionProblem = connectionRunning, ""
					w.update(*result.State)
					if w.manager.connected != nil {
						w.manager.connected()
						w.manager.connected = nil
					}
					w.sendTerminalSplitResize()
					if inventory.Inventory != nil {
						w.updateAgentInventory(ipc.AgentInventoryUpdate{AgentInventoryStatus: *inventory.Inventory, Agents: inventory.Agents})
					}
					if w.settingsOpen {
						w.openSettings()
					}
					w.refreshPermissionStatus()
				})
				if remote.Welcome.Capabilities&ipc.AttentionV1 != 0 {
					var synced ipc.Result
					syncCtx, stop := context.WithTimeout(w.ctx, time.Second)
					err := remote.Call(syncCtx, ipc.Control{Op: "attentionSync"}, &synced)
					stop()
					if err == nil && synced.Attention != nil {
						w.post(func() {
							if w.client == remote {
								w.updateAttention(*synced.Attention)
							}
						})
					}
				}
				if remote.Welcome.Capabilities&ipc.GitV1 != 0 {
					watchCtx, stop := context.WithTimeout(w.ctx, time.Second)
					_ = remote.Call(watchCtx, ipc.Control{Op: "gitWatch"}, nil)
					stop()
				}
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
					case versions := <-remote.GitUpdates():
						w.post(func() {
							if w.client == remote {
								w.updateWatchGitVersions(versions, time.Now())
							}
						})
					case <-remote.InventoryChanges():
						updates := remote.TakeInventoryChanges()
						w.post(func() {
							if w.client == remote {
								for _, update := range updates {
									w.updateAgentInventory(update)
								}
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
						w.connection = connectionReconnecting
						w.syncPanes()
					}
				})
			} else {
				remote.Close()
				if err != nil && startup == nil {
					w.post(func() { w.connection, w.connectionProblem = connectionFailed, err.Error() })
				}
			}
		} else {
			if errors.Is(err, ipc.ErrVersion) {
				autoLaunch = false
				stopStartup()
				startup = nil
				w.post(func() { w.connection, w.connectionProblem = connectionIncompatible, "" })
			} else if autoLaunch && missingDaemon(err) {
				autoLaunch = false
				ctx, stop := context.WithCancel(w.ctx)
				stopStartup = stop
				result := make(chan error, 1)
				startup = result
				go func() { result <- w.manager.launch(ctx) }()
			} else if !missingDaemon(err) && startup == nil {
				w.post(func() {
					if w.connection != connectionStartupFailed {
						w.connection, w.connectionProblem = connectionFailed, err.Error()
					}
				})
			}
		}
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
			backoff = min(2*backoff, 2*time.Second)
		case err := <-startup:
			stopStartup()
			startup = nil
			if err != nil {
				w.post(func() {
					w.connection, w.connectionProblem = connectionStartupFailed, i18n.ErrorText(i18n.Current(), err)
				})
			}
		case <-w.reconnect:
			stopStartup()
			startup = nil
			autoLaunch = true
			backoff = 100 * time.Millisecond
			w.post(func() { w.connection, w.connectionProblem = connectionConnecting, "" })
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
	for id, split := range w.aiInspectionViews {
		session := state.Session(split.view.session)
		if session == nil || session.Pane(id) == nil {
			split.inspection.reset()
			delete(w.aiInspectionViews, id)
		}
	}
	if w.known && state.Revision < w.state.Revision {
		return
	}
	previous := w.view.pane
	filesAIChanged := w.state.Settings.FileAIMarksEnabled() != state.Settings.FileAIMarksEnabled()
	w.state, w.known = state, true
	if filesAIChanged {
		w.filesAIGeneration++
		w.inspection.files.git.index.clearAttribution()
		w.queueFileGitRefresh()
	}
	if w.manager != nil && w.manager.app != nil {
		w.manager.observeLanguage(state)
	}
	w.checkToolOperation()
	w.sessionTitles = nil
	previousSession, previousTab := w.view.session, w.view.tab
	initialize := !w.tabsInitialized && len(state.Sessions) > 0
	if initialize {
		w.tabsInitialized = true
		if w.target == "" {
			w.view.selectSession(state.Sessions[0].ID)
		}
	}
	if w.target != "" {
		if w.state.Session(w.target) != nil {
			w.view.selectSession(w.target)
			w.target = ""
		}
	}
	if w.view.session == "" && len(w.state.Sessions) > 0 {
		w.view.selectSession(w.state.Sessions[0].ID)
	}
	if w.view.session != "" {
		w.view.update(w.state.Sessions)
	}
	w.loadCurrentTabs()
	w.applyTarget()
	if w.view.pane != previous {
		w.focusPending = true
	}
	if initialize || previousSession != w.view.session || previousTab != w.view.tab {
		w.tabScrollActive = true
		w.persistSidebar()
	}
	w.syncPanes()
	w.updateAttention(state.Attention)
}

func (w *Window) updateAttention(attention model.Attention) {
	if attention.Revision < w.attention.Revision {
		return
	}
	previous := w.attention
	w.attention = attention
	if w.manager != nil && w.manager.active == w {
		w.manager.updateAttentionBadge()
		if w.attentionLoaded {
			if event := w.newAttentionToast(previous, attention); event.Sequence != 0 {
				w.attentionToast = event
			}
			for key, event := range attention.Latest {
				if event.Unread && event.NotificationFallback && !sameAttentionFallback(previous.Latest[key], event) {
					w.refreshPermissionStatus()
					break
				}
			}
		}
	}
	w.attentionLoaded = true
}

func (w *Window) showSession(id string) {
	if id != w.view.session && w.activeFileGroup() == nil && w.confirmWorkspaceLeave(func() { w.showSession(id) }) {
		return
	}
	if w.state.Session(id) == nil {
		w.target = id
		return
	}
	w.target = ""
	w.tabsInitialized = true
	w.tabScrollActive = true
	if id != w.view.session {
		w.notificationFocus = ""
	}
	w.view.selectSession(id)
	w.view.update(w.state.Sessions)
	w.loadCurrentTabs()
	w.focusPending = true
	w.syncPanes()
	w.invalidate()
	w.persistSidebar()
}

func (w *Window) call(request ipc.Control, done func(ipc.Result)) {
	if w.client == nil || w.busy {
		return
	}
	remote := w.client
	w.stampTerminalPalette(&request)
	revision := w.state.Revision
	request.Revision = &revision
	w.busy = true
	go func() {
		timeout := 8 * time.Second
		if request.Op == "chatCreate" || request.Op == "terminalToChat" || request.Op == "terminalFork" {
			timeout = 40 * time.Second
		} else if request.Command.AgentKind() == model.Claude || request.Command.AgentKind() == model.Codex || request.Command.Kind == model.AgentTool || request.Op == "remoteAgentTerminal" {
			timeout = 26 * time.Second
		}
		ctx, cancel := context.WithTimeout(w.ctx, timeout)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, request, &result)
		w.post(func() {
			w.busy = false
			if err != nil {
				w.reportProblem(err.Error())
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
	w.rememberPane(pane)
	if w.view.maximized != "" {
		w.view.maximized = pane
	}
	w.focusPending = true
	w.invalidate()
}

func (w *Window) number(n int) {
	if s := w.state.Session(w.view.session); s != nil {
		root := s.Root
		if tab := w.currentTab(s); tab != nil {
			root = tab.Root
		}
		leaves := root.Leaves()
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
	bind("CmdOrCtrl+T", w.openNewTab)
	for _, key := range []string{"Up", "Down", "Enter", "CmdOrCtrl+Enter"} {
		if _, err := uihost.ShortcutWithContext(w.surface, key, uihost.ShortcutContextOptions{}, func(k uihost.ShortcutContext) bool {
			p := &w.agentPicker
			if !p.open || !p.searchFocused || k.Composing {
				return false
			}
			if k.Event.Down {
				switch key {
				case "Up":
					p.move--
				case "Down":
					p.move++
				case "Enter", "CmdOrCtrl+Enter":
					p.submit, p.alternate = true, key == "CmdOrCtrl+Enter"
				}
				w.invalidate()
			}
			return true
		}); err != nil {
			log.Printf("agent picker shortcut %s: %v", key, err)
		}
	}
	if _, err := uihost.ShortcutWithContext(w.surface, "Enter", uihost.ShortcutContextOptions{}, func(k uihost.ShortcutContext) bool {
		if w.agentPicker.open || w.settingsOpen || w.paletteOpen || k.Composing || !k.TextInput {
			return false
		}
		tab := w.currentTab(w.state.Session(w.view.session))
		if tab == nil {
			return false
		}
		conversationID := tab.ConversationID
		if pane := w.state.Session(w.view.session).Pane(w.view.pane); pane != nil && pane.ChatOpen {
			conversationID = pane.ConversationID
		}
		view := w.chats[conversationID]
		if view == nil || !view.composerFocused || view.composer.modelsOpen || view.composer.confirmOpen {
			return false
		}
		if k.Event.Down && !k.Event.Repeat {
			view.submit = true
			w.invalidate()
		}
		return true
	}); err != nil {
		log.Printf("chat send shortcut: %v", err)
	}
	if _, err := uihost.ShortcutWithContext(w.surface, "CmdOrCtrl+Enter", uihost.ShortcutContextOptions{}, func(k uihost.ShortcutContext) bool {
		g := &w.inspection.git
		if k.Composing || w.settingsOpen || w.paletteOpen || w.inspection.page != gitPage ||
			g.status == nil || g.workbench.activeView() != gitWorkbenchChanges || !w.gitDraft().focused || g.workbench.pending != nil {
			return false
		}
		if k.Event.Down && !k.Event.Repeat {
			w.submitGitCommit(false)
			w.invalidate()
		}
		return true
	}); err != nil {
		log.Printf("Git commit shortcut: %v", err)
	}
	bind("CmdOrCtrl+Shift+J", w.switchAgentSurface)
	bind("CmdOrCtrl+Shift+E", func() { w.openInspectionTab(model.FilesTab, nil) })
	bind("CmdOrCtrl+Shift+G", func() { w.openInspectionTab(model.GitTab, nil) })
	for key, step := range map[string]int{"F7": 1, "Shift+F7": -1} {
		if _, err := uihost.ShortcutWithContext(w.surface, key, uihost.ShortcutContextOptions{}, func(k uihost.ShortcutContext) bool {
			if w.settingsOpen || w.paletteOpen || w.inspection.page != gitPage || len(w.inspection.git.hunks) == 0 || w.inspection.git.allChanges {
				return false
			}
			if k.Event.Down {
				w.inspection.git.moveHunk(step)
				w.invalidate()
			}
			return true
		}); err != nil {
			log.Printf("shortcut %s: %v", key, err)
		}
	}
	bind("Ctrl+Tab", w.previousTab)
	if runtime.GOOS == "darwin" {
		bind("Cmd+Q", func() {
			w.quitWithFileDrafts()
		})
	}
	bind("CmdOrCtrl+Shift+N", func() { w.manager.Open(w.view.session, true, "") })
	bind("CmdOrCtrl+B", w.toggleSidebar)
	bind("CmdOrCtrl+K", func() {
		w.inspection.files.workspaceSearch.quickOpen = false
		w.paletteAttention = false
		w.paletteOpen = !w.paletteOpen
	})
	bind("CmdOrCtrl+,", func() { w.openSettingsSection(generalSection) })
	bind("CmdOrCtrl+=", func() { w.zoomFileImage(1.25) })
	bind("CmdOrCtrl+Shift+=", func() { w.zoomFileImage(1.25) })
	bind("CmdOrCtrl+Minus", func() { w.zoomFileImage(.8) })
	bind("CmdOrCtrl+F", func() {
		if w.settingsOpen {
			w.settingsSearchFocus = true
		} else if !w.paletteOpen && w.inspection.page == gitPage && w.inspection.git.workbench.edit.state == nil {
			w.inspection.git.workbench.findOpen = true
		} else if w.inspection.page == filesPage && !w.paletteOpen && !w.agentPicker.open {
			w.showWorkspaceFind(false)
		} else if pane := w.terms[w.view.pane]; !w.paletteOpen && w.inspection.page == terminalPage && pane != nil {
			pane.find, pane.findFocus = true, true
		}
	})
	for key, action := range map[string]func(){
		"CmdOrCtrl+P": w.showWorkspaceQuickOpen,
		"CmdOrCtrl+Shift+F": func() {
			if w.canSearchFiles() {
				w.beginFileSearch(".")
			}
		},
		"CmdOrCtrl+Alt+F": func() { w.showWorkspaceFind(true) },
		"CmdOrCtrl+S":     w.saveWorkspaceEdit,
	} {
		if _, err := uihost.ShortcutWithContext(w.surface, key, uihost.ShortcutContextOptions{}, func(k uihost.ShortcutContext) bool {
			if w.inspection.page != filesPage || w.settingsOpen || w.paletteOpen || w.agentPicker.open || k.Composing {
				return false
			}
			if k.Event.Down && !k.Event.Repeat {
				action()
				w.invalidate()
			}
			return true
		}); err != nil {
			log.Printf("file workspace shortcut %s: %v", key, err)
		}
	}
	bind("CmdOrCtrl+D", func() { w.split(model.Across) })
	bind("CmdOrCtrl+Shift+D", func() { w.split(model.Down) })
	bind("CmdOrCtrl+Alt+Left", func() { w.view.move(w.state.Session(w.view.session), -1); w.setPane(w.view.pane) })
	bind("CmdOrCtrl+Alt+Right", func() { w.view.move(w.state.Session(w.view.session), 1); w.setPane(w.view.pane) })
	bind("CmdOrCtrl+Shift+Enter", w.view.toggleMax)
	for i := range 9 {
		key := "CmdOrCtrl+" + strconv.Itoa(i+1)
		if _, err := uihost.ShortcutWithContext(w.surface, key, uihost.ShortcutContextOptions{}, func(k uihost.ShortcutContext) bool {
			if k.Composing || k.TextInput {
				return false
			}
			if k.Event.Down && !k.Event.Repeat {
				g := &w.inspection.git
				if i < 4 && !w.settingsOpen && !w.paletteOpen && w.inspection.page == gitPage && g.status != nil && g.status.Repository {
					w.changeGitWorkbenchView(gitWorkbenchView(gitWorkbenchOptions()[i].Value))
				} else {
					w.tabNumber(i)
				}
				w.invalidate()
			}
			return true
		}); err != nil {
			log.Printf("shortcut %s: %v", key, err)
		}
		bind("CmdOrCtrl+Alt+"+strconv.Itoa(i+1), func() { w.number(i) })
	}
	bind("CmdOrCtrl+Shift+[", func() { w.cycleTab(-1) })
	bind("CmdOrCtrl+Shift+]", func() { w.cycleTab(1) })
	bind("CmdOrCtrl+W", w.closeCurrentPane)
	bind("CmdOrCtrl+Shift+W", func() { w.closeTab(w.tabs.active) })
	if _, err := uihost.ShortcutWithContext(w.surface, "Shift+F10", uihost.ShortcutContextOptions{}, func(key uihost.ShortcutContext) bool {
		if w.settingsOpen || w.paletteOpen || w.inspection.page != terminalPage || w.terminalFocus == "" {
			return false
		}
		if key.Event.Down && !key.Event.Repeat {
			w.terminalMenuRequest = w.terminalFocus
			w.invalidate()
		}
		return true
	}); err != nil {
		log.Printf("terminal menu shortcut: %v", err)
	}
}
