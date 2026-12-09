package window

import (
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui/theme"
)

// Helpers that only tests call; the app uses the variants they wrap.

func workspaceTheme(dark bool, _ *theme.Color) *theme.Theme {
	if dark {
		return theme.Shadcn(theme.Dark())
	}
	return theme.Shadcn()
}

func (w *Window) tabTitles(session model.Session) map[string]string {
	return uniqueTabTitles(session, w.tabTitle)
}

func readSidebarWidth(profile ipc.Profile) float32 {
	return float32(readWindowSettings(profile).SidebarWidth)
}

func writeSidebarWidth(profile ipc.Profile, width int) error {
	settings := readWindowSettings(profile)
	settings.SidebarWidth = width
	return writeWindowSettings(profile, settings)
}

func (g *fileTabGroup) activeTab() *fileTab { return g.active }
