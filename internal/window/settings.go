package window

import (
	"encoding/json"
	"log"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/tangoui/ohtty/internal/ipc"
)

func (w *Window) sidebarPixels() float32 {
	if w.sidebarWidth == 0 {
		return initialSidebarWidth
	}
	return w.sidebarWidth
}

func (w *Window) setSidebarWidth(pixels float32) {
	width := clampSidebar(int(pixels + .5))
	if float32(width) == w.sidebarPixels() {
		return
	}
	w.sidebarWidth = float32(width)
	if w.manager == nil {
		return
	}
	w.persistSidebar()
}

func (w *Window) persistSidebar() {
	if w.manager == nil || w.aiInspectionTab != nil {
		return
	}
	settings := w.manager.sidebar
	settings.SidebarCollapsed, settings.CollapsedGroups = w.sidebarCollapsed, maps.Clone(w.collapsedGroups)
	if w.slot == 0 {
		settings.SidebarWidth = int(w.sidebarPixels())
	}
	if settings.Workspaces == nil {
		settings.Workspaces = make(map[int]workspaceSettings)
	}
	settings.Workspaces[w.slot] = workspaceSettings{Active: w.view.session, Expanded: maps.Clone(w.expanded), Inspection: maps.Clone(w.inspection.prefs), SidebarWidth: int(w.sidebarPixels())}
	w.manager.sidebar = settings
	w.manager.scheduleSidebarWrite()
}

func (m *Manager) scheduleSidebarWrite() {
	if m.app == nil {
		m.writeSidebar()
		return
	}
	if m.saveSidebarTimer != nil {
		m.saveSidebarTimer.Stop()
	}
	m.sidebarWriteID++
	id := m.sidebarWriteID
	m.saveSidebarTimer = time.AfterFunc(180*time.Millisecond, func() {
		m.app.Post(func() {
			if id == m.sidebarWriteID {
				m.flushSidebar()
			}
		})
	})
}

func (m *Manager) flushSidebar() {
	if m.saveSidebarTimer == nil {
		return
	}
	m.saveSidebarTimer.Stop()
	m.saveSidebarTimer = nil
	m.sidebarWriteID++
	m.writeSidebar()
}

func (m *Manager) writeSidebar() {
	if err := writeWindowSettings(m.profile, m.sidebar); err != nil {
		log.Printf("save window settings: %v", err)
	}
}

func (w *Window) toggleSidebar() {
	w.notificationCenterOpen = false
	w.sidebarCollapsed = !w.sidebarCollapsed
	w.persistSidebar()
}

func (w *Window) toggleGroup(group string) {
	if w.collapsedGroups == nil {
		w.collapsedGroups = make(map[string]bool)
	}
	w.collapsedGroups[group] = !w.collapsedGroups[group]
	w.persistSidebar()
}

const (
	initialSidebarWidth = 250
	minSidebarWidth     = 180
)

type windowSettings struct {
	PermissionHintDismissed   bool                      `json:"permissionHintDismissed,omitempty"`
	NotificationHintDismissed bool                      `json:"notificationHintDismissed,omitempty"`
	PageSplits                map[string]float32        `json:"pageSplits,omitempty"`
	SidebarPresentation       sidebarPreferences        `json:"sidebarPresentation,omitzero"`
	SidebarWidth              int                       `json:"sidebarWidth"`
	SidebarCollapsed          bool                      `json:"sidebarCollapsed,omitempty"`
	CollapsedGroups           map[string]bool           `json:"collapsedGroups,omitempty"`
	Workspaces                map[int]workspaceSettings `json:"workspaces,omitempty"`
	Appearance                string                    `json:"appearance,omitempty"`
	TerminalFontSize          int                       `json:"terminalFontSize,omitempty"`
	TerminalAppearance        terminalAppearance        `json:"terminalAppearance,omitzero"`
}

type workspaceSettings struct {
	SidebarWidth int                             `json:"sidebarWidth,omitempty"`
	Active       string                          `json:"active,omitempty"`
	Expanded     map[string]bool                 `json:"expanded,omitempty"`
	Inspection   map[string]inspectionPreference `json:"inspection,omitempty"`
}

func readSidebarWidth(profile ipc.Profile) float32 {
	return float32(readWindowSettings(profile).SidebarWidth)
}

func readWindowSettings(profile ipc.Profile) windowSettings {
	data, err := os.ReadFile(filepath.Join(profile.Root, "window.json"))
	if err != nil {
		return windowSettings{SidebarWidth: initialSidebarWidth}
	}
	var settings windowSettings
	if json.Unmarshal(data, &settings) != nil {
		return windowSettings{SidebarWidth: initialSidebarWidth}
	}
	if settings.SidebarWidth == 0 {
		settings.SidebarWidth = initialSidebarWidth
	}
	settings.SidebarWidth = clampSidebar(settings.SidebarWidth)
	return settings
}

func writeSidebarWidth(profile ipc.Profile, width int) error {
	settings := readWindowSettings(profile)
	settings.SidebarWidth = width
	return writeWindowSettings(profile, settings)
}

func writeWindowSettings(profile ipc.Profile, settings windowSettings) error {
	if err := ipc.Prepare(profile); err != nil {
		return err
	}
	file, err := os.CreateTemp(profile.Root, "window-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	settings.SidebarWidth = clampSidebar(settings.SidebarWidth)
	err = json.NewEncoder(file).Encode(settings)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), filepath.Join(profile.Root, "window.json"))
}

func clampSidebar(width int) int {
	return max(minSidebarWidth, width)
}

func (w *Window) pageSplit(key string) float32 {
	if w.manager == nil {
		return w.pageSplits[key]
	}
	return w.manager.sidebar.PageSplits[key]
}

func (w *Window) setPageSplit(key string, value float32) {
	if value == w.pageSplit(key) {
		return
	}
	if w.manager == nil {
		if w.pageSplits == nil {
			w.pageSplits = make(map[string]float32)
		}
		w.pageSplits[key] = value
		return
	}
	if w.manager.sidebar.PageSplits == nil {
		w.manager.sidebar.PageSplits = make(map[string]float32)
	}
	w.manager.sidebar.PageSplits[key] = value
	w.manager.scheduleSidebarWrite()
}
