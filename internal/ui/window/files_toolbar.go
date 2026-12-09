package window

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/theme"
)

type fileRootCrumb struct {
	label, relative string
}

func fileRootCrumbs(relativeDirectory string) []fileRootCrumb {
	if !validFileGitPath(relativeDirectory) {
		return nil
	}
	var crumbs []fileRootCrumb
	var relative string
	for component := range strings.SplitSeq(relativeDirectory, "/") {
		relative = path.Join(relative, component)
		crumbs = append(crumbs, fileRootCrumb{inspectLabel(component), relative})
	}
	return crumbs
}

func (w *Window) fileWorkbenchToolbar(c *ui.Context, session *model.Session) {
	f := &w.inspection.files
	ui.Row(c, func() {
		if session != nil && f.root.Path != "" && f.root.Path != filepath.Clean(session.Dir) &&
			f.root.Path != f.resolvedSessionDirectory(session.Dir) &&
			w.client != nil && w.client.Welcome.Capabilities&ipc.TypedTabsV1 != 0 {
			if ui.Button(c, i18n.Text("fileWorkspace.sessionDirectory")).Small().Text().
				Layout(layout.Shrink(0)).Clicked() {
				w.openInspectionTabIn(model.FilesTab, nil, true)
			}
		}
		w.fileRootPath(c)
		w.workspaceFileFilterInput(c)
		ui.Div(c, layout.Grow(1))
		if w.hasFileWorkbenchGit() && (f.changesOnlyAvailable() || f.git.limited) {
			w.fileChangesChip(c)
		}
		w.fileViewMenu(c, session)
		if w.hasWorkspaceSearch() {
			toolButton(c, lucide.FileSearch, i18n.Text("fileWorkspace.quickOpen"), false, w.showWorkspaceQuickOpen)
			toolButton(c, lucide.Search, i18n.Text("fileWorkspace.fullSearch"), false, func() { w.beginFileSearch(".") })
		}
		toolButton(c, lucide.RefreshCw, i18n.Text("remote.refreshFiles"), false, func() {
			w.fileContextAction("refresh", ".", nil)
		})
	}, layout.PadVH(4, 10), layout.Gap(5), layout.Middle(), layout.MinW(0)).Bg(c.Theme.BgContainer)
	if f.git.limited {
		ui.Text(c, i18n.Text("fileWorkspace.gitStatusTooLarge")).Size(c.Theme.FontSizeSM).
			Color(c.Theme.Warning.Text).Layout(layout.PadVH(3, 10))
	}
}

func (f *fileInspection) resolvedSessionDirectory(directory string) string {
	if f.sessionDir != directory {
		f.sessionDir = directory
		f.sessionDirResolved = filepath.Clean(directory)
		if real, err := filepath.EvalSymlinks(directory); err == nil {
			f.sessionDirResolved = real
		}
	}
	return f.sessionDirResolved
}

func (w *Window) fileChangesChip(c *ui.Context) {
	f := &w.inspection.files
	label := i18n.Text("fileWorkspace.changesOnly")
	selected := f.showingOnlyChanges()
	background := c.Theme.BgContainer
	border, foreground := c.Theme.BorderSecondary, c.Theme.Text
	if selected {
		background = theme.Mix(background, c.Theme.Primary.Base, .14)
		foreground = theme.EnsureContrast(c.Theme.Primary.Base, background, 4.5, c.Theme.Text)
		border = foreground
	} else if f.git.limited {
		foreground = c.Theme.TextSecondary
	}
	const height = 24
	chip := ui.Row(c, func() {
		if selected {
			ui.Icon(c, lucide.Check).Size(13).Color(foreground)
		}
		ui.Text(c, label).Size(c.Theme.FontSizeSM).NoWrap().Color(foreground)
	}, layout.H(height), layout.PadVH(0, 8), layout.Gap(5), layout.Middle(), layout.Shrink(0)).
		Radius(height/2).Border(1, border).Semantics(a11y.RoleButton, label)
	if f.git.limited {
		chip.A11yState(a11y.Disabled)
		return
	}
	hit := chip.Focusable(input.CursorPointer)
	if selected {
		chip.Bg(background).A11yState(a11y.Selected)
	} else if hit.Hovered {
		chip.Bg(c.Theme.ItemHoverBg)
	}
	if hit.FocusVisible {
		chip.Border(1, c.Theme.FocusRing)
	}
	if hit.Clicked {
		w.setFilesChangesOnly(!selected)
	}
}

func (w *Window) fileRootPath(c *ui.Context) {
	f := &w.inspection.files
	root := f.root.Path
	if root == "" {
		root = f.source.directory
	}
	directory := ""
	if len(f.selected) != 0 {
		key := f.selected[0]
		directory = path.Dir(key)
		if key == f.selectedFolder {
			directory = key
		}
	}
	rootLabel := inspectLabel(homePath(w.home, root))
	ui.Row(c, func() {
		ui.Tooltip(c, rootLabel, func() {
			ui.Text(c, rootLabel).Size(c.Theme.FontSizeSM).Secondary().
				NoWrap().Ellipsis().Layout(layout.Shrink(1), layout.MinW(0))
		})
		if f.root.Path != "" && w.client != nil && w.client.Welcome.Capabilities&ipc.FileActionsV1 != 0 {
			for _, crumb := range fileRootCrumbs(directory) {
				ui.Icon(c, lucide.ChevronRight).Size(10).Color(c.Theme.TextTertiary)
				if ui.Button(c, crumb.label).Small().Text().Clicked() {
					w.fileContextAction("pin", crumb.relative, nil)
				}
			}
		}
	}, layout.Middle(), layout.Gap(2), layout.MinW(0), layout.MaxW(315), layout.Shrink(4)).Clip()
}

func (w *Window) fileViewMenu(c *ui.Context, session *model.Session) {
	pref := w.inspectionPreference()
	wrap := !pref.NoFileWrap
	if state := w.inspection.files.doc().text; state != nil && !state.LargeFile() {
		wrap = state.WordWrap() != editor.WrapOff
	}
	initialWrap := wrap
	minimap := !pref.NoFileMinimap
	initialMinimap := minimap
	items := []ui.MenuItem{
		{Key: "ignore", Label: i18n.Text("remote.respectGitignore")},
		{Key: "hidden", Label: i18n.Text("remote.showHiddenFiles")},
		{Key: "wrap", Label: i18n.Text("fileWorkspace.wordWrap")},
		{Key: "minimap", Label: i18n.Text("fileWorkspace.minimap")},
	}
	initial := pref
	menu := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Size(ui.Small).
		Check("ignore", &pref.RespectIgnore).Check("hidden", &pref.ShowHidden).Check("wrap", &wrap).Check("minimap", &minimap)
	label := i18n.Text("fileWorkspace.view")
	var button *ui.Box
	var hit ui.Interaction
	dismissibleDropdown(c, menu, func() {
		button = ui.Row(c, func() {
			ui.Text(c, label).Size(c.Theme.FontSizeSM).NoWrap()
			ui.Icon(c, lucide.ChevronDown).Size(12).Color(c.Theme.TextSecondary)
		}, layout.H(28), layout.Middle(), layout.PadVH(0, 8), layout.Gap(4), layout.Shrink(0)).
			Radius(c.Theme.RadiusSM).Semantics(a11y.RoleButton, label)
		hit = button.Focusable(input.CursorPointer)
	})
	var active float32
	if hit.Hovered || hit.Pressed || menu.IsOpen() {
		active = 1
	}
	hover := c.Anim(button.ID(), "hover", active, c.Theme.DurationMid)
	button.Bg(theme.Fade(c.Theme.BgTextHover, float64(hover)))
	if hit.FocusVisible {
		button.Border(2, c.Theme.FocusRing)
	}
	if wrap != initialWrap {
		w.setFileWrap(wrap)
	}
	if minimap != initialMinimap {
		w.setFileMinimap(minimap)
	}
	if pref.RespectIgnore != initial.RespectIgnore || pref.ShowHidden != initial.ShowHidden {
		update := func() {
			current := w.inspectionPreference()
			current.RespectIgnore, current.ShowHidden = pref.RespectIgnore, pref.ShowHidden
			w.saveInspectionPreference(current)
			if session != nil {
				if tab := w.currentTab(session); tab != nil {
					w.syncFiles(session, tab, current)
				}
			}
		}
		w.confirmFileReload(update)
	}
}

func (w *Window) setFileMinimap(enabled bool) {
	pref := w.inspectionPreference()
	pref.NoFileMinimap = !enabled
	w.saveInspectionPreference(pref)
	applyFileMinimap(w.inspection.files.doc().text, enabled)
	w.invalidate()
}

func (w *Window) setFileWrap(enabled bool) {
	pref := w.inspectionPreference()
	pref.NoFileWrap = !enabled
	w.saveInspectionPreference(pref)
	applyFileWordWrap(w.inspection.files.doc().text, enabled)
	w.invalidate()
}
